package logic

import (
	"encoding/json"
	"gorm.io/gorm"
	"l4d2-manager-next/db"
	"l4d2-manager-next/model"
	"path/filepath"
	"strings"
	"time"
)

func PopulateMapDownloadTimes(summaries map[string]MapSummary) {
	if db.ServiceDB == nil || len(summaries) == 0 {
		return
	}
	names := make([]string, 0, len(summaries))
	ids := make([]string, 0, len(summaries))
	for name := range summaries {
		names = append(names, name)
		ids = append(ids, strings.TrimSuffix(name, filepath.Ext(name)))
	}
	var matches []model.MapDownloadFile
	if err := db.ServiceDB.Where("filename IN ?", names).Order("completed_at DESC").Find(&matches).Error; err == nil {
		for _, match := range matches {
			item := summaries[match.Filename]
			if item.DownloadedAt == "" {
				item.DownloadedAt = match.CompletedAt.UTC().Format(time.RFC3339)
				summaries[match.Filename] = item
			}
		}
	}
	var legacy []model.MapRegistry
	if err := db.ServiceDB.Where("map_id IN ? AND status = ?", ids, "installed").Order("installed_at DESC").Find(&legacy).Error; err != nil {
		return
	}
	for _, row := range legacy {
		name := row.MapID + ".vpk"
		if item, ok := summaries[name]; ok && item.DownloadedAt == "" {
			item.DownloadedAt = row.InstalledAt
			summaries[name] = item
		}
	}
	for name, summary := range summaries {
		if summary.DownloadedAt == "" && summary.Workshop != nil {
			if stamp, err := time.Parse(time.RFC3339, summary.Workshop.DownloadedAt); err == nil {
				summary.DownloadedAt = stamp.UTC().Format(time.RFC3339)
				summaries[name] = summary
			}
		}
	}
}

func SaveMapDownload(task model.MapDownloadTask, files []string) error {
	if db.ServiceDB == nil {
		return nil
	}
	raw, err := json.Marshal(files)
	if err != nil {
		return err
	}
	task.FilesJSON = string(raw)
	return db.ServiceDB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&task).Error; err != nil {
			return err
		}
		for _, filename := range files {
			entry := model.MapDownloadFile{TaskID: task.ID, Filename: filename, CompletedAt: task.CompletedAt}
			if err := tx.Save(&entry).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
