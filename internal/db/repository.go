package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var (
	// ErrTaskStateConflict indicates that a task is not in a state that allows the requested transition.
	ErrTaskStateConflict = errors.New("task state conflict")
)

const (
	maxTaskErrorLength   = 4096
	migrationLockName    = "tfengine:schema_migration"
	migrationLockTimeout = 60
)

// ClaimResult describes whether a worker acquired a task attempt.
type ClaimResult struct {
	Claimed    bool
	Recovered  bool
	Attempt    int
	ClaimToken string
}

// Repository handles all database operations
type Repository struct {
	db *gorm.DB
}

// NewRepository creates a new database repository
func NewRepository(dsn string) (*Repository, error) {
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		// Avoid logging SQL parameters (task variables, logs, credentials) at Info level.
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(25)
		sqlDB.SetMaxIdleConns(5)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
	}

	// Serialize schema upgrades across all API/worker instances and clean legacy
	// duplicate artifacts before GORM adds the composite unique index.
	if err := migrateDatabase(db); err != nil {
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	return &Repository{db: db}, nil
}

func migrateDatabase(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var acquired sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", migrationLockName, migrationLockTimeout).Scan(&acquired); err != nil {
		return fmt.Errorf("failed to acquire migration lock: %w", err)
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return fmt.Errorf("timed out acquiring database migration lock")
	}
	defer func() {
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer releaseCancel()
		_, _ = conn.ExecContext(releaseCtx, "SELECT RELEASE_LOCK(?)", migrationLockName)
	}()

	if db.Migrator().HasTable(&TfTaskFile{}) {
		// Old versions appended duplicate artifact rows for the same task. Keep the
		// newest row of each (task_id, file_name) pair so AutoMigrate can create the
		// unique index without failing startup.
		if err := db.Exec(`DELETE older FROM tf_task_files older
			INNER JOIN tf_task_files newer
			ON older.task_id = newer.task_id AND older.file_name = newer.file_name AND older.id < newer.id`).Error; err != nil {
			return fmt.Errorf("failed to deduplicate task artifacts: %w", err)
		}
	}

	if err := db.AutoMigrate(&TfTask{}, &TfTaskFile{}, &CloudAccount{}); err != nil {
		return err
	}
	return nil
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

func truncateErrorMsg(errorMsg string) string {
	const suffix = "... (truncated)"
	if len(errorMsg) <= maxTaskErrorLength {
		return strings.ToValidUTF8(errorMsg, "\uFFFD")
	}
	cut := maxTaskErrorLength - len(suffix)
	if cut < 0 {
		cut = 0
	}
	// Align to a UTF-8 rune boundary so MySQL strict mode never rejects a partial character.
	for cut > 0 && !utf8.RuneStart(errorMsg[cut]) {
		cut--
	}
	return strings.ToValidUTF8(errorMsg[:cut], "\uFFFD") + suffix
}

func taskStatusUpdates(status TaskStatus, errorMsg string, now time.Time) map[string]interface{} {
	updates := map[string]interface{}{
		"status":     status,
		"updated_at": now,
	}
	switch status {
	case StatusRunning:
		updates["error_msg"] = ""
		updates["finished_at"] = nil
	case StatusSuccess:
		updates["error_msg"] = ""
		updates["finished_at"] = &now
	case StatusFailed, StatusCancelled:
		updates["error_msg"] = truncateErrorMsg(errorMsg)
		updates["finished_at"] = &now
	default:
		if errorMsg != "" {
			updates["error_msg"] = truncateErrorMsg(errorMsg)
		}
	}
	return updates
}

// UpdateTaskStatus updates the status of a task without an attempt fence.
func (r *Repository) UpdateTaskStatus(ctx context.Context, taskID string, status TaskStatus, errorMsg string) error {
	now := time.Now()
	updates := taskStatusUpdates(status, errorMsg, now)
	return r.db.WithContext(ctx).Model(&TfTask{}).Where("id = ?", taskID).Updates(updates).Error
}

// UpdateTaskStatusForClaim updates status only for the current attempt and worker claim,
// preventing a stale worker that lost its lease from overwriting newer results.
func (r *Repository) UpdateTaskStatusForClaim(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken string,
	status TaskStatus,
	errorMsg string,
) error {
	now := time.Now()
	updates := taskStatusUpdates(status, errorMsg, now)
	res := r.db.WithContext(ctx).Model(&TfTask{}).
		Where("id = ? AND attempt = ? AND claim_token = ?", taskID, attempt, claimToken).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return fmt.Errorf("%w: task %s attempt %d claim is no longer current", ErrTaskStateConflict, taskID, attempt)
	}
	return nil
}

// MarkTaskQueued atomically moves a pending/failed/queued task to queued and allocates a new attempt number.
// Allowing queued lets operators recover tasks orphaned by an API crash or an unreachable queue.
func (r *Repository) MarkTaskQueued(ctx context.Context, taskID string) (previous TaskStatus, attempt int, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task TfTask
		if err := tx.Where("id = ?", taskID).First(&task).Error; err != nil {
			return err
		}
		if task.Status != StatusPending && task.Status != StatusFailed && task.Status != StatusQueued {
			return fmt.Errorf("%w: current status is %s", ErrTaskStateConflict, task.Status)
		}
		previous = task.Status
		attempt = task.Attempt + 1
		res := tx.Model(&TfTask{}).
			Where("id = ? AND status = ? AND attempt = ?", taskID, task.Status, task.Attempt).
			Updates(map[string]interface{}{
				"status":      StatusQueued,
				"attempt":     attempt,
				"claim_token": "",
				"updated_at":  time.Now(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrTaskStateConflict
		}
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	return previous, attempt, nil
}

// RestoreTaskStatusAfterEnqueueFailure rolls back a queued transition when enqueue itself failed.
// The attempt number is intentionally NOT decremented: attempts must remain monotonic so a
// reused Asynq task ID can never refer to a retained completed/archived message.
func (r *Repository) RestoreTaskStatusAfterEnqueueFailure(
	ctx context.Context,
	taskID string,
	attempt int,
	previous TaskStatus,
) error {
	res := r.db.WithContext(ctx).Model(&TfTask{}).
		Where("id = ? AND status = ? AND attempt = ?", taskID, StatusQueued, attempt).
		Updates(map[string]interface{}{
			"status":     previous,
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return fmt.Errorf("%w: failed to restore status for task %s", ErrTaskStateConflict, taskID)
	}
	return nil
}

// ClaimTask atomically transitions a queued/pending/failed task attempt to running and records the worker.
// A redelivered message whose task is still running on the same attempt means the previous
// worker lost its Asynq lease. The task is reclaimed with a fresh claim token so all late
// writes from the old worker are fenced out.
func (r *Repository) ClaimTask(ctx context.Context, taskID string, attempt int, workerPod string) (ClaimResult, error) {
	now := time.Now()
	claimToken := uuid.NewString()
	res := r.db.WithContext(ctx).Model(&TfTask{}).
		Where("id = ? AND attempt = ? AND status IN ?", taskID, attempt,
			[]TaskStatus{StatusPending, StatusQueued, StatusFailed}).
		Updates(map[string]interface{}{
			"status":      StatusRunning,
			"worker_pod":  workerPod,
			"claim_token": claimToken,
			"error_msg":   "",
			"finished_at": nil,
			"updated_at":  now,
		})
	if res.Error != nil {
		return ClaimResult{}, res.Error
	}
	if res.RowsAffected == 1 {
		return ClaimResult{Claimed: true, Attempt: attempt, ClaimToken: claimToken}, nil
	}

	var current TfTask
	err := r.db.WithContext(ctx).Select("id", "attempt", "status").Where("id = ?", taskID).First(&current).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ClaimResult{}, nil
		}
		return ClaimResult{}, err
	}
	if current.Attempt != attempt || current.Status != StatusRunning {
		return ClaimResult{}, nil
	}

	res = r.db.WithContext(ctx).Model(&TfTask{}).
		Where("id = ? AND attempt = ? AND status = ?", taskID, attempt, StatusRunning).
		Updates(map[string]interface{}{
			"status":      StatusRunning,
			"worker_pod":  workerPod,
			"claim_token": claimToken,
			"error_msg":   "",
			"updated_at":  now,
		})
	if res.Error != nil {
		return ClaimResult{}, res.Error
	}
	if res.RowsAffected == 1 {
		return ClaimResult{Claimed: true, Recovered: true, Attempt: attempt, ClaimToken: claimToken}, nil
	}
	return ClaimResult{}, nil
}

// UpdateTaskLogs appends logs to a task only for the current claim.
func (r *Repository) UpdateTaskLogs(ctx context.Context, taskID string, attempt int, claimToken, logs string) error {
	return r.db.WithContext(ctx).Model(&TfTask{}).
		Where("id = ? AND attempt = ? AND claim_token = ?", taskID, attempt, claimToken).
		Update("logs", gorm.Expr("CONCAT(COALESCE(logs, ''), ?)", logs)).Error
}

// UpdateTaskWorker sets the worker pod for a task
func (r *Repository) UpdateTaskWorker(ctx context.Context, taskID string, workerPod string) error {
	return r.db.WithContext(ctx).Model(&TfTask{}).Where("id = ?", taskID).
		Update("worker_pod", workerPod).Error
}

// GetTasksByStatus retrieves tasks by status; an empty status returns all tasks.
func (r *Repository) GetTasksByStatus(ctx context.Context, status TaskStatus, limit int) ([]*TfTask, error) {
	var tasks []*TfTask
	query := r.db.WithContext(ctx).Order("created_at DESC")
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	err := query.Find(&tasks).Error
	return tasks, err
}

// GetTasksByParentID retrieves all child tasks for a given parent task ID
func (r *Repository) GetTasksByParentID(ctx context.Context, parentTaskID string) ([]*TfTask, error) {
	var tasks []*TfTask
	err := r.db.WithContext(ctx).Where("parent_task_id = ?", parentTaskID).Order("created_at DESC").Find(&tasks).Error
	return tasks, err
}

// File Operations

// SaveTaskFile saves a task file
func (r *Repository) SaveTaskFile(ctx context.Context, file *TfTaskFile) error {
	return r.db.WithContext(ctx).Create(file).Error
}

// SaveTaskFiles replaces task files for a task claim in a single DB transaction.
// The claim fence prevents a stale worker from overwriting artifacts of a newer attempt/claim.
func (r *Repository) SaveTaskFiles(ctx context.Context, taskID string, attempt int, claimToken string, files []*TfTaskFile) error {
	if len(files) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task TfTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "attempt", "claim_token").Where("id = ?", taskID).First(&task).Error; err != nil {
			return err
		}
		if task.Attempt != attempt || task.ClaimToken != claimToken {
			return fmt.Errorf("%w: task %s attempt %d claim is no longer current",
				ErrTaskStateConflict, taskID, attempt)
		}
		for _, file := range files {
			if file.TaskID != taskID {
				return fmt.Errorf("artifact %q belongs to task %s, expected %s", file.FileName, file.TaskID, taskID)
			}
		}
		if err := tx.Where("task_id = ?", taskID).Delete(&TfTaskFile{}).Error; err != nil {
			return err
		}
		return tx.CreateInBatches(files, 100).Error
	})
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
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Order("id ASC").Find(&files).Error
	return files, err
}

// GetTaskFilesByType retrieves files by task ID and file type
func (r *Repository) GetTaskFilesByType(ctx context.Context, taskID string, fileType FileType) ([]*TfTaskFile, error) {
	var files []*TfTaskFile
	err := r.db.WithContext(ctx).Where("task_id = ? AND file_type = ?", taskID, fileType).Order("id ASC").Find(&files).Error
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
