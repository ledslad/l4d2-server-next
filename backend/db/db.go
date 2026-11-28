package db

import (
	"l4d2-manager-next/consts"
	"l4d2-manager-next/model"
	"log"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB
var PlayerStatsDB *gorm.DB
var AuditDB *gorm.DB
var ServiceDB *gorm.DB

func InitDB() {
	var err error
	// 使用 glebarez/sqlite (纯 Go 驱动)
	if err = consts.EnsureManagerDataPath(); err != nil {
		log.Printf("Failed to create manager data directory: %v", err)
		return
	}
	DB, err = gorm.Open(sqlite.Open(consts.MonitorDBPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		log.Printf("Failed to connect to database: %v", err)
		return
	}

	// 开启 WAL 模式以提高并发写入性能
	DB.Exec("PRAGMA journal_mode = WAL;")

	// 自动迁移
	err = DB.AutoMigrate(&model.SystemMetric{})
	if err != nil {
		log.Printf("Failed to migrate database: %v", err)
		return
	}

	// 启动自动清理任务
	go startCleanupTask()
}

func InitPlayerStatsDB() {
	var err error
	if err = consts.EnsureManagerDataPath(); err != nil {
		log.Printf("Failed to create manager data directory: %v", err)
		return
	}

	PlayerStatsDB, err = gorm.Open(sqlite.Open(consts.PlayerStatsDBPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		log.Printf("Failed to connect to player stats database: %v", err)
		return
	}

	PlayerStatsDB.Exec("PRAGMA journal_mode = WAL;")

	err = PlayerStatsDB.AutoMigrate(&model.PlayerStatSnapshot{}, &model.PlayerStatPlayer{})
	if err != nil {
		log.Printf("Failed to migrate player stats database: %v", err)
		PlayerStatsDB = nil
	}
}

func InitAuditDB() {
	var err error
	if err = consts.EnsureManagerDataPath(); err != nil {
		log.Printf("Failed to create manager data directory: %v", err)
		return
	}

	AuditDB, err = gorm.Open(sqlite.Open(consts.AuditDBPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		log.Printf("Failed to connect to audit database: %v", err)
		AuditDB = nil
		return
	}

	AuditDB.Exec("PRAGMA journal_mode = WAL;")
	AuditDB.Exec("PRAGMA busy_timeout = 5000;")

	if err = AuditDB.AutoMigrate(&model.AuditLog{}); err != nil {
		log.Printf("Failed to migrate audit database: %v", err)
		AuditDB = nil
	}
}

// InitServiceDB opens the durable API database used by the former standalone
// l4d2-service. Keeping the same SQLite path and table names lets Next take
// over without discarding task history, registry rows, or the delete
// whitelist. The path is configured through L4D2_SERVICE_DB_PATH and defaults
// to data/service.sqlite3.
func InitServiceDB() {
	if err := consts.EnsureManagerDataPath(); err != nil {
		log.Printf("Failed to create service database directory: %v", err)
		return
	}

	var err error
	ServiceDB, err = gorm.Open(sqlite.Open(consts.ServiceDBPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		log.Printf("Failed to connect to service database: %v", err)
		ServiceDB = nil
		return
	}
	ServiceDB.Exec("PRAGMA journal_mode = WAL;")
	ServiceDB.Exec("PRAGMA busy_timeout = 5000;")
	if err := ServiceDB.AutoMigrate(
		&model.ServiceTask{},
		&model.MapRegistry{},
		&model.MapDeleteWhitelist{},
		&model.ServiceSetting{},
		&model.MapDownloadTask{},
		&model.MapDownloadFile{},
	); err != nil {
		log.Printf("Failed to migrate service database: %v", err)
		ServiceDB = nil
	}
}

func startCleanupTask() {
	ticker := time.NewTicker(24 * time.Hour)
	for range ticker.C {
		if DB == nil {
			continue
		}
		// 保留3天数据: 3 * 24 * 3600 = 259200 秒
		expiration := time.Now().Unix() - 259200
		if err := DB.Where("timestamp < ?", expiration).Delete(&model.SystemMetric{}).Error; err != nil {
			log.Printf("Failed to cleanup old metrics: %v", err)
		}
	}
}
