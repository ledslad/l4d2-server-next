package logic

import (
	"errors"
	"l4d2-manager-next/db"
	"l4d2-manager-next/model"
	"strings"
	"time"

	"gorm.io/gorm"
)

// RecordServiceInstall records the same Workshop-to-map association that the
// standalone service recorded after a successful download.
func RecordServiceInstall(workshopID string, mapIDs []string, source string) error {
	if db.ServiceDB == nil {
		return errors.New("service database is unavailable")
	}
	workshopID = strings.TrimSpace(workshopID)
	if workshopID == "" || !allDigits(workshopID) {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	seen := make(map[string]struct{})
	for _, value := range mapIDs {
		mapID := strings.TrimSpace(strings.TrimSuffix(value, ".vpk"))
		if mapID == "" {
			continue
		}
		mapIDKey := strings.ToLower(mapID)
		if _, ok := seen[mapIDKey]; ok {
			continue
		}
		seen[mapIDKey] = struct{}{}
		row := model.MapRegistry{
			MapID:       mapID,
			WorkshopID:  workshopID,
			Source:      strings.TrimSpace(source),
			Status:      "installed",
			InstalledAt: now,
			DeletedAt:   nil,
			UpdatedAt:   now,
		}
		var existing model.MapRegistry
		err := db.ServiceDB.Where("map_id = ? AND workshop_id = ?", mapID, workshopID).First(&existing).Error
		if err == nil {
			if err := db.ServiceDB.Model(&existing).Updates(map[string]any{
				"source": source, "status": "installed", "installed_at": now,
				"deleted_at": nil, "updated_at": now,
			}).Error; err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := db.ServiceDB.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func ServiceRegistryRows(query, status string, limit int) ([]model.MapRegistry, error) {
	if db.ServiceDB == nil {
		return nil, errors.New("service database is unavailable")
	}
	if limit <= 0 {
		limit = 100
	}
	q := db.ServiceDB.Order("updated_at DESC").Limit(limit)
	if status == "installed" || status == "deleted" {
		q = q.Where("status = ?", status)
	}
	if strings.TrimSpace(query) != "" {
		needle := "%" + strings.TrimSpace(query) + "%"
		q = q.Where("map_id LIKE ? OR workshop_id LIKE ? OR source LIKE ?", needle, needle, needle)
	}
	var rows []model.MapRegistry
	return rows, q.Find(&rows).Error
}

func ServiceWorkshopIDsForMap(mapID string, status string) ([]string, error) {
	if db.ServiceDB == nil {
		return nil, errors.New("service database is unavailable")
	}
	q := db.ServiceDB.Model(&model.MapRegistry{}).Where("map_id = ?", strings.TrimSuffix(mapID, ".vpk"))
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var rows []model.MapRegistry
	if err := q.Order("updated_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]string, 0, len(rows))
	seen := make(map[string]struct{})
	for _, row := range rows {
		if _, ok := seen[row.WorkshopID]; ok {
			continue
		}
		seen[row.WorkshopID] = struct{}{}
		result = append(result, row.WorkshopID)
	}
	return result, nil
}

func MarkServiceMapDeleted(mapID string) error {
	if db.ServiceDB == nil {
		return errors.New("service database is unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return db.ServiceDB.Model(&model.MapRegistry{}).
		Where("map_id = ? AND status = ?", strings.TrimSuffix(mapID, ".vpk"), "installed").
		Updates(map[string]any{"status": "deleted", "deleted_at": now, "updated_at": now}).Error
}

func ListServiceDeleteWhitelist() ([]model.MapDeleteWhitelist, error) {
	if db.ServiceDB == nil {
		return nil, errors.New("service database is unavailable")
	}
	var rows []model.MapDeleteWhitelist
	err := db.ServiceDB.Order("workshop_id ASC").Find(&rows).Error
	return rows, err
}

func ServiceDeleteWhitelistContains(ids []string) (string, error) {
	rows, err := ListServiceDeleteWhitelist()
	if err != nil {
		return "", err
	}
	allowed := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		allowed[strings.TrimSpace(id)] = struct{}{}
	}
	for _, row := range rows {
		if _, ok := allowed[row.WorkshopID]; ok {
			return row.WorkshopID, nil
		}
	}
	return "", nil
}
