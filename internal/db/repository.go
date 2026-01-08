package db

import (
	"context"
	"fmt"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Repository handles all database operations
type Repository struct {
	db *gorm.DB
}

// NewRepository creates a new database repository
func NewRepository(dsn string) (*Repository, error) {
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	// Auto migrate tables
	if err := db.AutoMigrate(&TfTask{}, &TfTaskFile{}, &CloudAccount{}); err != nil {
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	return &Repository{db: db}, nil
}

// GetDB returns the underlying GORM DB instance
func (r *Repository) GetDB() *gorm.DB {
	return r.db
}

// Task Operations

// CreateTask creates a new task
func (r *Repository) CreateTask(ctx context.Context, task *TfTask) error {
	return r.db.WithContext(ctx).Create(task).Error
}

// GetTask retrieves a task by ID
func (r *Repository) GetTask(ctx context.Context, taskID string) (*TfTask, error) {
	var task TfTask
	err := r.db.WithContext(ctx).Where("id = ?", taskID).First(&task).Error
	if err != nil {
		return nil, err
	}
	return &task, nil
}

// UpdateTaskStatus updates the status of a task
func (r *Repository) UpdateTaskStatus(ctx context.Context, taskID string, status TaskStatus, errorMsg string) error {
	updates := map[string]interface{}{
		"status":     status,
		"updated_at": time.Now(),
	}

	if errorMsg != "" {
		updates["error_msg"] = errorMsg
	}

	if status == StatusSuccess || status == StatusFailed || status == StatusCancelled {
		now := time.Now()
		updates["finished_at"] = &now
	}

	return r.db.WithContext(ctx).Model(&TfTask{}).Where("id = ?", taskID).Updates(updates).Error
}

// UpdateTaskLogs appends logs to a task
func (r *Repository) UpdateTaskLogs(ctx context.Context, taskID string, logs string) error {
	return r.db.WithContext(ctx).Model(&TfTask{}).Where("id = ?", taskID).
		Update("logs", gorm.Expr("CONCAT(logs, ?)", logs)).Error
}

// UpdateTaskWorker sets the worker pod for a task
func (r *Repository) UpdateTaskWorker(ctx context.Context, taskID string, workerPod string) error {
	return r.db.WithContext(ctx).Model(&TfTask{}).Where("id = ?", taskID).
		Update("worker_pod", workerPod).Error
}

// GetTasksByStatus retrieves tasks by status
func (r *Repository) GetTasksByStatus(ctx context.Context, status TaskStatus, limit int) ([]*TfTask, error) {
	var tasks []*TfTask
	err := r.db.WithContext(ctx).Where("status = ?", status).Limit(limit).Find(&tasks).Error
	return tasks, err
}

// GetTasksByParentID retrieves all child tasks for a given parent task ID
func (r *Repository) GetTasksByParentID(ctx context.Context, parentTaskID string) ([]*TfTask, error) {
	var tasks []*TfTask
	err := r.db.WithContext(ctx).Where("parent_task_id = ?", parentTaskID).Find(&tasks).Error
	return tasks, err
}

// File Operations

// SaveTaskFile saves a task file
func (r *Repository) SaveTaskFile(ctx context.Context, file *TfTaskFile) error {
	return r.db.WithContext(ctx).Create(file).Error
}

// SaveTaskFiles saves multiple task files in a transaction
func (r *Repository) SaveTaskFiles(ctx context.Context, files []*TfTaskFile) error {
	return r.db.WithContext(ctx).CreateInBatches(files, 100).Error
}

// GetTaskFile retrieves a task file by task ID and filename
func (r *Repository) GetTaskFile(ctx context.Context, taskID string, fileName string) (*TfTaskFile, error) {
	var file TfTaskFile
	err := r.db.WithContext(ctx).Where("task_id = ? AND file_name = ?", taskID, fileName).First(&file).Error
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// GetTaskFiles retrieves all files for a task
func (r *Repository) GetTaskFiles(ctx context.Context, taskID string) ([]*TfTaskFile, error) {
	var files []*TfTaskFile
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Find(&files).Error
	return files, err
}

// GetTaskFilesByType retrieves files by task ID and file type
func (r *Repository) GetTaskFilesByType(ctx context.Context, taskID string, fileType FileType) ([]*TfTaskFile, error) {
	var files []*TfTaskFile
	err := r.db.WithContext(ctx).Where("task_id = ? AND file_type = ?", taskID, fileType).Find(&files).Error
	return files, err
}

// CloudAccount Operations

// GetCloudAccount retrieves a cloud account by ID
func (r *Repository) GetCloudAccount(ctx context.Context, accountID string) (*CloudAccount, error) {
	var account CloudAccount
	err := r.db.WithContext(ctx).Where("id = ?", accountID).First(&account).Error
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// CreateCloudAccount creates a new cloud account
func (r *Repository) CreateCloudAccount(ctx context.Context, account *CloudAccount) error {
	return r.db.WithContext(ctx).Create(account).Error
}

// UpdateCloudAccount updates a cloud account
func (r *Repository) UpdateCloudAccount(ctx context.Context, account *CloudAccount) error {
	return r.db.WithContext(ctx).Save(account).Error
}

// DeleteCloudAccount deletes a cloud account
func (r *Repository) DeleteCloudAccount(ctx context.Context, accountID string) error {
	return r.db.WithContext(ctx).Where("id = ?", accountID).Delete(&CloudAccount{}).Error
}

// Close closes the database connection
func (r *Repository) Close() error {
	sqlDB, err := r.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
