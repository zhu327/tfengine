package db

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// TaskStatus represents the status of a task
type TaskStatus string

const (
	StatusPending   TaskStatus = "pending"
	StatusQueued    TaskStatus = "queued"
	StatusRunning   TaskStatus = "running"
	StatusSuccess   TaskStatus = "success"
	StatusFailed    TaskStatus = "failed"
	StatusCancelled TaskStatus = "cancelled"
)

// TaskType represents the type of terraform operation
type TaskType string

const (
	TaskTypePlan      TaskType = "PLAN"
	TaskTypeApply     TaskType = "APPLY"
	TaskTypeDestroy   TaskType = "DESTROY"
	TaskTypeDiscovery TaskType = "DISCOVERY"
)

// FileType represents the type of task file
type FileType string

const (
	FileTypePlanBinary FileType = "PLAN_BINARY"
	FileTypeText       FileType = "TEXT"
	FileTypeJSON       FileType = "JSON"
	FileTypeState      FileType = "STATE"
	FileTypeTerraform  FileType = "TERRAFORM"
)

// JSON is a custom type for GORM to handle JSON fields
type JSON map[string]interface{}

// Value implements the driver.Valuer interface
func (j JSON) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	bytes, err := json.Marshal(j)
	if err != nil {
		return nil, err
	}
	return string(bytes), nil
}

// Scan implements the sql.Scanner interface
func (j *JSON) Scan(value interface{}) error {
	if value == nil {
		*j = nil
		return nil
	}

	var bytes []byte
	switch v := value.(type) {
	case []byte:
		bytes = v
	case string:
		bytes = []byte(v)
	default:
		return fmt.Errorf("failed to unmarshal JSON value: %T", value)
	}

	if len(bytes) == 0 {
		*j = nil
		return nil
	}
	// Clear any previously decoded entries so reusing the struct (e.g. GORM
	// scanning into a recycled value) cannot leak keys from an earlier row.
	*j = nil
	return json.Unmarshal(bytes, j)
}

// TfTask represents a terraform task
type TfTask struct {
	ID             string     `gorm:"primaryKey;type:varchar(36)"`
	ParentTaskID   string     `gorm:"index;type:varchar(36)"` // Reference to parent task (e.g., Apply references Plan, Destroy references Apply)
	TaskType       TaskType   `gorm:"type:varchar(20)"`
	TemplateDir    string     `gorm:"type:varchar(255)"`
	Variables      JSON       `gorm:"type:json"`
	CloudAccountID string     `gorm:"index;type:varchar(50)"`
	Status         TaskStatus `gorm:"index;type:varchar(20)"`
	Attempt        int        `gorm:"not null;default:0"`
	ClaimToken     string     `gorm:"type:varchar(36)"`
	// HOSTNAME / Kubernetes pod names can exceed 50 characters; a shorter
	// column makes ClaimTask fail with "Data too long" on every task.
	WorkerPod  string `gorm:"type:varchar(255)"`
	Commands   JSON   `gorm:"type:json"`
	Logs       string `gorm:"type:longtext"`
	ErrorMsg   string `gorm:"type:text"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
	FinishedAt *time.Time
}

// TableName specifies the table name for TfTask
func (TfTask) TableName() string {
	return "tf_tasks"
}

// TfTaskFile represents a file artifact from a terraform task
type TfTaskFile struct {
	ID       uint     `gorm:"primaryKey"`
	TaskID   string   `gorm:"uniqueIndex:idx_task_file;type:varchar(36)"`
	FileName string   `gorm:"uniqueIndex:idx_task_file;type:varchar(255)"`
	Content  []byte   `gorm:"type:longblob"`
	FileType FileType `gorm:"type:varchar(20)"`
}

// TableName specifies the table name for TfTaskFile
func (TfTaskFile) TableName() string {
	return "tf_task_files"
}

// CloudAccount represents a cloud provider account (for credential management)
// This is a placeholder structure - actual implementation depends on your credential storage
type CloudAccount struct {
	ID           string `gorm:"primaryKey;type:varchar(50)"`
	ProviderType string `gorm:"type:varchar(20)"` // aliyun, aws, tencent, huawei, kingsoft, volcano
	AccessKey    string `gorm:"type:varchar(255)"`
	SecretKey    string `gorm:"type:varchar(255)"` // Should be encrypted in production
	Region       string `gorm:"type:varchar(50)"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TableName specifies the table name for CloudAccount
func (CloudAccount) TableName() string {
	return "cloud_accounts"
}
