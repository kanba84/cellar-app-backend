package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cellar-app/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PendingWineLabelImageRepository struct {
	db *gorm.DB
}

func NewPendingWineLabelImageRepository(db *gorm.DB) *PendingWineLabelImageRepository {
	return &PendingWineLabelImageRepository{db: db}
}

func (r *PendingWineLabelImageRepository) Create(image *model.PendingWineLabelImage) error {
	return r.db.Create(image).Error
}

func (r *PendingWineLabelImageRepository) DeletePending(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).
		Where("id = ? AND status = ?", id, "pending").
		Delete(&model.PendingWineLabelImage{}).Error
}

func (r *PendingWineLabelImageRepository) GetRegistered(id string) (*model.PendingWineLabelImage, error) {
	var image model.PendingWineLabelImage
	if err := r.db.Where("id = ? AND status = ?", id, "registered").First(&image).Error; err != nil {
		return nil, err
	}
	return &image, nil
}

func (r *PendingWineLabelImageRepository) CompleteRegistrationConversion(id string, wineID uint, processingURL, imageURL string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var image model.PendingWineLabelImage
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND status = ? AND wine_id = ?", id, "registered", wineID).
			First(&image).Error; err != nil {
			return err
		}
		wineUpdate := tx.Model(&model.Wine{}).
			Where("id = ? AND label_image_url = ?", wineID, processingURL).
			Update("label_image_url", imageURL)
		if wineUpdate.Error != nil {
			return wineUpdate.Error
		}
		if wineUpdate.RowsAffected != 1 {
			return errors.New("wine label image changed during conversion")
		}
		return tx.Model(&image).Update("mime_type", "image/jpeg").Error
	})
}

func (r *PendingWineLabelImageRepository) ReadOwned(ctx context.Context, id, ownerID, sessionID string, now time.Time, readFile func(model.PendingWineLabelImage) ([]byte, error)) ([]byte, error) {
	var data []byte
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var image model.PendingWineLabelImage
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND owner_id = ? AND session_id = ? AND status = ? AND expires_at > ?", id, ownerID, sessionID, "pending", now).
			First(&image).Error
		if err != nil {
			return err
		}
		var errRead error
		data, errRead = readFile(image)
		return errRead
	})
	return data, err
}

func (r *PendingWineLabelImageRepository) CancelOwned(ctx context.Context, id, ownerID, sessionID string, removeFile func(model.PendingWineLabelImage) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var image model.PendingWineLabelImage
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND owner_id = ? AND session_id = ? AND status = ?", id, ownerID, sessionID, "pending").
			First(&image).Error
		if err != nil {
			return err
		}
		if err := removeFile(image); err != nil {
			return err
		}
		return tx.Delete(&image).Error
	})
}

func (r *PendingWineLabelImageRepository) DeleteExpired(ctx context.Context, now time.Time, removeFile func(model.PendingWineLabelImage) error) (int, error) {
	const batchSize = 100
	deleted := 0
	var failures []error

	for {
		var ids []string
		if err := r.db.WithContext(ctx).Model(&model.PendingWineLabelImage{}).
			Where("status = ? AND expires_at <= ?", "pending", now).
			Order("expires_at, id").Limit(batchSize).Pluck("id", &ids).Error; err != nil {
			failures = append(failures, fmt.Errorf("listing expired pending wine images: %w", err))
			break
		}
		if len(ids) == 0 {
			break
		}

		progress := 0
		for _, id := range ids {
			wasDeleted := false
			err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var image model.PendingWineLabelImage
				err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
					Where("id = ? AND status = ? AND expires_at <= ?", id, "pending", now).
					First(&image).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				if err != nil {
					return err
				}
				if err := removeFile(image); err != nil {
					return fmt.Errorf("removing expired image %s: %w", id, err)
				}
				if err := tx.Delete(&image).Error; err != nil {
					return fmt.Errorf("deleting expired image record %s: %w", id, err)
				}
				wasDeleted = true
				return nil
			})
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if wasDeleted {
				deleted++
				progress++
			}
		}
		if progress == 0 {
			break
		}
	}

	return deleted, errors.Join(failures...)
}
