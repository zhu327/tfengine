package db

import (
	"testing"
	"time"
)

func TestTaskStatus(t *testing.T) {
	statuses := []TaskStatus{
		StatusPending,
		StatusRunning,
		StatusSuccess,
		StatusFailed,
		StatusCancelled,
	}

	for _, status := range statuses {
		if status == "" {
			t.Errorf("Status should not be empty")
		}
	}
}

func TestTaskType(t *testing.T) {
	types := []TaskType{
		TaskTypePlan,
		TaskTypeApply,
		TaskTypeDestroy,
		TaskTypeDiscovery,
	}

	for _, taskType := range types {
		if taskType == "" {
			t.Errorf("TaskType should not be empty")
		}
	}
}

func TestJSONValue(t *testing.T) {
	j := JSON{
		"key1": "value1",
		"key2": 123,
		"key3": true,
	}

	value, err := j.Value()
	if err != nil {
		t.Fatalf("Value() failed: %v", err)
	}

	if value == nil {
		t.Error("Value should not be nil")
	}
}

func TestJSONScan(t *testing.T) {
	var j JSON
	data := []byte(`{"key1":"value1","key2":123}`)

	err := j.Scan(data)
	if err != nil {
		t.Fatalf("Scan() failed: %v", err)
	}

	if j["key1"] != "value1" {
		t.Errorf("Expected key1=value1, got %v", j["key1"])
	}
}

func TestJSONScanClearsPreviousEntries(t *testing.T) {
	j := JSON{"stale": float64(1), "keep": float64(2)}
	if err := j.Scan([]byte(`{"keep":3}`)); err != nil {
		t.Fatalf("Scan() failed: %v", err)
	}
	if _, ok := j["stale"]; ok {
		t.Errorf("stale key leaked from previous value: %v", j)
	}
	if j["keep"] != float64(3) {
		t.Errorf("expected keep=3, got %v", j["keep"])
	}

	if err := j.Scan([]byte{}); err != nil {
		t.Fatalf("Scan(empty) failed: %v", err)
	}
	if j != nil {
		t.Errorf("expected nil map after scanning empty value, got %v", j)
	}
}

func TestTfTaskTableName(t *testing.T) {
	task := TfTask{}
	if task.TableName() != "tf_tasks" {
		t.Errorf("Expected table name 'tf_tasks', got '%s'", task.TableName())
	}
}

func TestTfTaskFileTableName(t *testing.T) {
	file := TfTaskFile{}
	if file.TableName() != "tf_task_files" {
		t.Errorf("Expected table name 'tf_task_files', got '%s'", file.TableName())
	}
}

func TestCloudAccountTableName(t *testing.T) {
	account := CloudAccount{}
	if account.TableName() != "cloud_accounts" {
		t.Errorf("Expected table name 'cloud_accounts', got '%s'", account.TableName())
	}
}

func TestTfTaskCreation(t *testing.T) {
	task := TfTask{
		ID:             "test-id",
		ParentTaskID:   "parent-task-123",
		TaskType:       TaskTypePlan,
		TemplateDir:    "/templates/test",
		Variables:      JSON{"var1": "value1"},
		CloudAccountID: "account-1",
		Status:         StatusPending,
		WorkerPod:      "worker-1",
		Commands:       JSON{"cmd": "plan"},
		Logs:           "test logs",
		ErrorMsg:       "",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	if task.ID != "test-id" {
		t.Error("Task ID not set correctly")
	}
	if task.TaskType != TaskTypePlan {
		t.Error("Task type not set correctly")
	}
	if task.Status != StatusPending {
		t.Error("Task status not set correctly")
	}
}
