package database

import (
	"cellar-app/model"

	"gorm.io/gorm"
)

func Migrate(db *gorm.DB) error {
	if db.Migrator().HasTable("pending_wine_images") && !db.Migrator().HasTable("pending_wine_label_images") {
		if err := db.Migrator().RenameTable("pending_wine_images", "pending_wine_label_images"); err != nil {
			return err
		}
		for _, indexes := range [][2]string{
			{"idx_pending_wine_images_owner_session", "idx_pending_wine_label_images_owner_session"},
			{"idx_pending_wine_images_status_expiry", "idx_pending_wine_label_images_status_expiry"},
		} {
			if db.Migrator().HasIndex(&model.PendingWineLabelImage{}, indexes[0]) {
				if err := db.Migrator().RenameIndex(&model.PendingWineLabelImage{}, indexes[0], indexes[1]); err != nil {
					return err
				}
			}
		}
	}
	return db.AutoMigrate(
		&model.Country{},
		&model.WineType{},
		&model.DesignationType{},
		&model.Region{},
		&model.Appellation{},
		&model.Grape{},
		&model.Wine{},
		&model.Bottle{},
		&model.WineGrape{},
		&model.InventoryDailySnapshot{},
		&model.InventoryDailySnapshotDetail{},
		&model.MCPRegistration{},
		&model.PendingWineLabelImage{},
	)
}
