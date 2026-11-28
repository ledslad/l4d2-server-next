package model

import "time"

type MapDownloadTask struct {
	ID          string `gorm:"primaryKey"`
	OwnerID     string `gorm:"index"`
	Title       string
	Filename    string
	FilesJSON   string
	CreatedAt   time.Time
	CompletedAt time.Time
	Size        int64
	Hidden      bool
}

type MapDownloadFile struct {
	TaskID      string `gorm:"primaryKey"`
	Filename    string `gorm:"primaryKey;index"`
	CompletedAt time.Time
}

// ServiceTask mirrors the durable task records used by the former Python
// service. JSON is kept as text so the existing service.sqlite3 can be opened
// and migrated without a data conversion step.
type ServiceTask struct {
	ID         string  `json:"id" gorm:"column:id;primaryKey"`
	Type       string  `json:"type" gorm:"column:type"`
	Status     string  `json:"status" gorm:"column:status"`
	Progress   float64 `json:"progress" gorm:"column:progress"`
	Message    string  `json:"message" gorm:"column:message"`
	InputJSON  string  `json:"-" gorm:"column:input_json"`
	ResultJSON string  `json:"-" gorm:"column:result_json"`
	CreatedAt  string  `json:"created_at" gorm:"column:created_at"`
	UpdatedAt  string  `json:"updated_at" gorm:"column:updated_at"`
}

func (ServiceTask) TableName() string { return "tasks" }

type MapRegistry struct {
	MapID       string  `json:"map_id" gorm:"column:map_id;primaryKey"`
	WorkshopID  string  `json:"workshop_id" gorm:"column:workshop_id;primaryKey"`
	Source      string  `json:"source" gorm:"column:source"`
	Status      string  `json:"status" gorm:"column:status"`
	InstalledAt string  `json:"installed_at" gorm:"column:installed_at"`
	DeletedAt   *string `json:"deleted_at" gorm:"column:deleted_at"`
	UpdatedAt   string  `json:"updated_at" gorm:"column:updated_at"`
}

func (MapRegistry) TableName() string { return "map_registry" }

type MapDeleteWhitelist struct {
	WorkshopID string `json:"workshop_id" gorm:"column:workshop_id;primaryKey"`
	CreatedAt  string `json:"created_at" gorm:"column:created_at"`
	UpdatedAt  string `json:"updated_at" gorm:"column:updated_at"`
}

func (MapDeleteWhitelist) TableName() string { return "map_delete_whitelist" }

type ServiceSetting struct {
	Key   string `gorm:"column:key;primaryKey"`
	Value string `gorm:"column:value"`
}

func (ServiceSetting) TableName() string { return "service_settings" }
