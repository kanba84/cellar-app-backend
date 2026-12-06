package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cellar-app/model"
	"cellar-app/repository"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	PendingWineLabelImageTTL       = 24 * time.Hour
	maxPendingWineLabelPixels      = 8_000_000
	pendingWineLabelImageDirectory = ".pending-wine-images"
)

var (
	ErrInvalidPendingWineLabelImage       = errors.New("invalid pending wine label image")
	ErrPendingWineLabelImageUnavailable   = errors.New("pending wine label image is unavailable")
	ErrPendingWineLabelImageStorageFailed = errors.New("pending wine label image storage failed")
)

type PendingWineLabelImageInfo struct {
	ID        string    `json:"upload_id"`
	MIMEType  string    `json:"mime_type"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) UploadPendingWineLabelImage(ctx context.Context, data []byte, declaredMIME, ownerID, sessionID string) (*PendingWineLabelImageInfo, error) {
	mimeType, extension, err := validatePendingWineLabelImage(data, declaredMIME)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ownerID) == "" || len(ownerID) > 255 || strings.TrimSpace(sessionID) == "" || len(sessionID) > 255 {
		return nil, ErrInvalidPendingWineLabelImage
	}

	id := uuid.NewString()
	pendingPath, err := pendingWineLabelImagePath(id, extension)
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().UTC().Add(PendingWineLabelImageTTL)
	imageRecord := &model.PendingWineLabelImage{
		ID:        id,
		OwnerID:   ownerID,
		SessionID: sessionID,
		MIMEType:  mimeType,
		Status:    "pending",
		ExpiresAt: expiresAt,
	}
	if err := s.PendingWineLabelImageRepo.Create(imageRecord); err != nil {
		return nil, err
	}
	failUpload := func(cause error) error {
		removeErr := os.Remove(pendingPath)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		if removeErr != nil {
			return fmt.Errorf("%w: %v", ErrPendingWineLabelImageStorageFailed, errors.Join(cause, removeErr))
		}
		deleteErr := s.PendingWineLabelImageRepo.DeletePending(ctx, id)
		if deleteErr != nil {
			return fmt.Errorf("%w: %v", ErrPendingWineLabelImageStorageFailed, errors.Join(cause, deleteErr))
		}
		return fmt.Errorf("%w: %v", ErrPendingWineLabelImageStorageFailed, cause)
	}
	if err := os.MkdirAll(filepath.Dir(pendingPath), 0700); err != nil {
		return nil, failUpload(err)
	}
	file, err := os.OpenFile(pendingPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, failUpload(err)
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return nil, failUpload(err)
	}
	if err := file.Close(); err != nil {
		return nil, failUpload(err)
	}
	return &PendingWineLabelImageInfo{ID: id, MIMEType: mimeType, ExpiresAt: expiresAt}, nil
}

func (s *Service) ReadPendingWineLabelImage(ctx context.Context, id, ownerID, sessionID string) ([]byte, string, error) {
	if !validPendingWineLabelImageID(id) {
		return nil, "", ErrPendingWineLabelImageUnavailable
	}
	var mimeType string
	data, err := s.PendingWineLabelImageRepo.ReadOwned(ctx, id, ownerID, sessionID, time.Now().UTC(), func(imageRecord model.PendingWineLabelImage) ([]byte, error) {
		mimeType = imageRecord.MIMEType
		return readPendingWineLabelImage(imageRecord)
	})
	if err != nil {
		return nil, "", normalizePendingWineLabelImageError(err)
	}
	return data, mimeType, nil
}

func (s *Service) CancelPendingWineLabelImage(ctx context.Context, id, ownerID, sessionID string) error {
	if !validPendingWineLabelImageID(id) {
		return ErrPendingWineLabelImageUnavailable
	}
	err := s.PendingWineLabelImageRepo.CancelOwned(ctx, id, ownerID, sessionID, removePendingWineLabelImage)
	if err != nil {
		return normalizePendingWineLabelImageError(err)
	}
	return nil
}

func (s *Service) CleanExpiredPendingWineLabelImages(ctx context.Context, now time.Time) (int, error) {
	return s.PendingWineLabelImageRepo.DeleteExpired(ctx, now.UTC(), removePendingWineLabelImage)
}

func (s *Service) pendingWineLabelImageRegistrationFinalizer(id, ownerID, sessionID string) (repository.MCPRegistrationFinalizer, func() bool) {
	finalizeImage := s.pendingWineLabelImageFinalizer(id, ownerID, sessionID)
	var finalizedWineID uint
	finalize := func(tx *gorm.DB, wineID uint) error {
		if err := finalizeImage(tx, wineID); err != nil {
			return err
		}
		finalizedWineID = wineID
		return nil
	}
	startProcessing := func() bool {
		if finalizedWineID == 0 {
			return false
		}
		go func() {
			if err := s.processRegisteredWineLabelImage(id, finalizedWineID); err != nil {
				log.Printf("MCP wine label image conversion failed for %s: %v", id, err)
			}
		}()
		return true
	}
	return finalize, startProcessing
}

func (s *Service) pendingWineLabelImageFinalizer(id, ownerID, sessionID string) repository.MCPRegistrationFinalizer {
	return func(tx *gorm.DB, wineID uint) error {
		if !validPendingWineLabelImageID(id) || ownerID == "" || sessionID == "" {
			return ErrPendingWineLabelImageUnavailable
		}
		var imageRecord model.PendingWineLabelImage
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND owner_id = ? AND session_id = ? AND status = ? AND expires_at > ?", id, ownerID, sessionID, "pending", time.Now().UTC()).
			First(&imageRecord).Error
		if err != nil {
			return normalizePendingWineLabelImageError(err)
		}

		extension, err := pendingWineLabelImageExtension(imageRecord.MIMEType)
		if err != nil {
			return ErrPendingWineLabelImageUnavailable
		}
		source, err := pendingWineLabelImagePath(imageRecord.ID, extension)
		if err != nil {
			return err
		}
		target, err := registeredWineLabelImagePath(imageRecord.ID, extension)
		if err != nil {
			return err
		}
		if err := os.Rename(source, target); err != nil {
			return fmt.Errorf("%w: %v", ErrPendingWineLabelImageStorageFailed, err)
		}
		undo := func() error {
			if err := os.Rename(target, source); err != nil {
				return fmt.Errorf("restoring pending wine label image file: %w", err)
			}
			return nil
		}

		processingURL := pendingWineLabelImageProcessingURL(imageRecord.ID)
		wineUpdate := tx.Model(&model.Wine{}).Where("id = ?", wineID).Update("label_image_url", processingURL)
		if wineUpdate.Error != nil || wineUpdate.RowsAffected != 1 {
			rollbackErr := undo()
			if wineUpdate.Error != nil {
				if rollbackErr != nil {
					return errors.Join(wineUpdate.Error, rollbackErr)
				}
				return wineUpdate.Error
			}
			if rollbackErr != nil {
				return errors.Join(errors.New("wine record was not found during image registration"), rollbackErr)
			}
			return errors.New("wine record was not found during image registration")
		}

		imageRecord.Status = "registered"
		imageRecord.WineID = &wineID
		if err := tx.Save(&imageRecord).Error; err != nil {
			if rollbackErr := undo(); rollbackErr != nil {
				return errors.Join(err, rollbackErr)
			}
			return err
		}
		return nil
	}
}

func pendingWineLabelImageProcessingURL(id string) string {
	return "https://cellar-app.local/labels/temp_thumbnail.png?pending_wine_label_image_id=" + id
}

func (s *Service) processRegisteredWineLabelImage(id string, wineID uint) error {
	if !validPendingWineLabelImageID(id) {
		return ErrPendingWineLabelImageUnavailable
	}
	imageRecord, err := s.PendingWineLabelImageRepo.GetRegistered(id)
	if err != nil {
		return normalizePendingWineLabelImageError(err)
	}
	if imageRecord.WineID == nil || *imageRecord.WineID != wineID {
		return ErrPendingWineLabelImageUnavailable
	}
	extension, err := pendingWineLabelImageExtension(imageRecord.MIMEType)
	if err != nil {
		return err
	}
	sourcePath, err := registeredWineLabelImagePath(id, extension)
	if err != nil {
		return err
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	data, readErr := io.ReadAll(io.LimitReader(source, MaxLabelImageBytes+1))
	closeErr := source.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	if len(data) == 0 || len(data) > MaxLabelImageBytes {
		return ErrInvalidPendingWineLabelImage
	}

	temporaryName := id + ".processing-" + uuid.NewString() + ".jpg"
	if err := s.SaveLabelImageBytes(data, temporaryName, imageRecord.MIMEType); err != nil {
		return err
	}
	temporaryPath := filepath.Join(IMAGE_OUTPUT_DIR, temporaryName)
	defer os.Remove(temporaryPath)

	thumbnailPath, err := registeredWineLabelImagePath(id, ".jpg")
	if err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, thumbnailPath); err != nil {
		return err
	}
	if err := s.PendingWineLabelImageRepo.CompleteRegistrationConversion(
		id,
		wineID,
		pendingWineLabelImageProcessingURL(id),
		"/labels/"+id,
	); err != nil {
		return err
	}
	if extension != ".jpg" {
		if err := os.Remove(sourcePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing original registered wine label image: %w", err)
		}
	}
	return nil
}

func validatePendingWineLabelImage(data []byte, declaredMIME string) (string, string, error) {
	if len(data) == 0 || len(data) > MaxLabelImageBytes {
		return "", "", ErrInvalidPendingWineLabelImage
	}
	mediaType, _, err := mime.ParseMediaType(declaredMIME)
	if err != nil || (mediaType != "image/jpeg" && mediaType != "image/png") {
		return "", "", ErrInvalidPendingWineLabelImage
	}
	detectedMIME := http.DetectContentType(data)
	if detectedMIME != mediaType {
		return "", "", ErrInvalidPendingWineLabelImage
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > maxPendingWineLabelPixels {
		return "", "", ErrInvalidPendingWineLabelImage
	}
	if (mediaType == "image/jpeg" && format != "jpeg") || (mediaType == "image/png" && format != "png") {
		return "", "", ErrInvalidPendingWineLabelImage
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return "", "", ErrInvalidPendingWineLabelImage
	}
	extension, _ := pendingWineLabelImageExtension(mediaType)
	return mediaType, extension, nil
}

func validPendingWineLabelImageID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

func pendingWineLabelImageExtension(mimeType string) (string, error) {
	switch mimeType {
	case "image/jpeg":
		return ".jpg", nil
	case "image/png":
		return ".png", nil
	default:
		return "", ErrInvalidPendingWineLabelImage
	}
}

func pendingWineLabelImagePath(id, extension string) (string, error) {
	return imagePath(id, extension, pendingWineLabelImageDirectory)
}

func registeredWineLabelImagePath(id, extension string) (string, error) {
	return imagePath(id, extension, "")
}

func imagePath(id, extension, directory string) (string, error) {
	if !validPendingWineLabelImageID(id) || (extension != ".jpg" && extension != ".png") {
		return "", ErrInvalidPendingWineLabelImage
	}
	baseDir, err := filepath.Abs(IMAGE_OUTPUT_DIR)
	if err != nil {
		return "", err
	}
	if directory != "" {
		baseDir = filepath.Join(baseDir, directory)
	}
	return filepath.Join(baseDir, id+extension), nil
}

func readPendingWineLabelImage(imageRecord model.PendingWineLabelImage) ([]byte, error) {
	extension, err := pendingWineLabelImageExtension(imageRecord.MIMEType)
	if err != nil {
		return nil, err
	}
	path, err := pendingWineLabelImagePath(imageRecord.ID, extension)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxLabelImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > MaxLabelImageBytes {
		return nil, ErrInvalidPendingWineLabelImage
	}
	return data, nil
}

func (s *Service) GetRegisteredWineLabelImage(id string) (string, string, error) {
	if !validPendingWineLabelImageID(id) {
		return legacyLabelImage(id)
	}
	imageRecord, err := s.PendingWineLabelImageRepo.GetRegistered(id)
	if err != nil {
		return "", "", normalizePendingWineLabelImageError(err)
	}
	extension, err := pendingWineLabelImageExtension(imageRecord.MIMEType)
	if err != nil {
		return "", "", ErrPendingWineLabelImageUnavailable
	}
	path, err := registeredWineLabelImagePath(id, extension)
	return path, imageRecord.MIMEType, err
}

func legacyLabelImage(name string) (string, string, error) {
	if filepath.Base(name) != name || len(name) > 255 {
		return "", "", ErrPendingWineLabelImageUnavailable
	}
	if name != "sample_thumbnail.png" && name != "sample_thumbnail2.png" {
		if !strings.HasPrefix(name, "thumb_") || (!strings.HasSuffix(name, ".jpg") && !strings.HasSuffix(name, ".png")) {
			return "", "", ErrPendingWineLabelImageUnavailable
		}
		for _, char := range name {
			if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') &&
				!(char >= '0' && char <= '9') && !strings.ContainsRune("._-", char) {
				return "", "", ErrPendingWineLabelImageUnavailable
			}
		}
	}
	path := filepath.Join(IMAGE_OUTPUT_DIR, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", ErrPendingWineLabelImageUnavailable
	}
	contentType := "image/png"
	if strings.HasSuffix(name, ".jpg") {
		contentType = "image/jpeg"
	}
	return path, contentType, nil
}

func removePendingWineLabelImage(imageRecord model.PendingWineLabelImage) error {
	extension, err := pendingWineLabelImageExtension(imageRecord.MIMEType)
	if err != nil {
		return err
	}
	pendingPath, err := pendingWineLabelImagePath(imageRecord.ID, extension)
	if err != nil {
		return err
	}
	registeredPath, err := registeredWineLabelImagePath(imageRecord.ID, extension)
	if err != nil {
		return err
	}
	for _, path := range []string{pendingPath, registeredPath} {
		err := os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func normalizePendingWineLabelImageError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, os.ErrNotExist) {
		return ErrPendingWineLabelImageUnavailable
	}
	return err
}
