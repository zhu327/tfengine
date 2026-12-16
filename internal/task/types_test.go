package task

import (
	"testing"

	"github.com/zhu327/tfengine/internal/db"
)

func TestTaskPayloadMarshalUnmarshal(t *testing.T) {
	payload := &TaskPayload{
		TaskID: "task-123",
	}

	// Marshal
	data, err := payload.Marshal()
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	// Unmarshal
	result, err := UnmarshalTaskPayload(data)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	// Verify
	if result.TaskID != payload.TaskID {
		t.Errorf("TaskID mismatch: got %s, want %s", result.TaskID, payload.TaskID)
	}
}

func TestGetMaxRetry(t *testing.T) {
	tests := []struct {
		taskType    db.TaskType
		expectedMax int
	}{
		{db.TaskTypePlan, 3},
		{db.TaskTypeApply, 3},
		{db.TaskTypeDestroy, 3},
		{db.TaskTypeDiscovery, 3},
		{"UNKNOWN", 0},
	}

	for _, tt := range tests {
		t.Run(string(tt.taskType), func(t *testing.T) {
			result := GetMaxRetry(tt.taskType)
			if result != tt.expectedMax {
				t.Errorf("GetMaxRetry(%s) = %d, want %d", tt.taskType, result, tt.expectedMax)
			}
		})
	}
}

func TestGetRetryDelay(t *testing.T) {
	tests := []struct {
		taskType      db.TaskType
		expectedDelay int
	}{
		{db.TaskTypePlan, 30},
		{db.TaskTypeApply, 60},
		{db.TaskTypeDestroy, 60},
		{db.TaskTypeDiscovery, 30},
		{"UNKNOWN", 30},
	}

	for _, tt := range tests {
		t.Run(string(tt.taskType), func(t *testing.T) {
			result := GetRetryDelay(tt.taskType)
			if result != tt.expectedDelay {
				t.Errorf("GetRetryDelay(%s) = %d, want %d", tt.taskType, result, tt.expectedDelay)
			}
		})
	}
}

func TestTaskTypeName(t *testing.T) {
	if TaskTypeName != "terraform:execute" {
		t.Errorf("TaskTypeName = %s, want terraform:execute", TaskTypeName)
	}
}

func TestQueueNames(t *testing.T) {
	if QueueCritical != "critical" {
		t.Errorf("QueueCritical = %s, want critical", QueueCritical)
	}
	if QueueDefault != "default" {
		t.Errorf("QueueDefault = %s, want default", QueueDefault)
	}
	if QueueLow != "low" {
		t.Errorf("QueueLow = %s, want low", QueueLow)
	}
}
