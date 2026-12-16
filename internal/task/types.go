package task

import (
	"encoding/json"
)

// TaskPayload represents the payload for a terraform task
type TaskPayload struct {
	TaskID   string `json:"task_id"`
	TaskType string `json:"task_type,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
}

// Marshal serializes the payload to JSON
func (p *TaskPayload) Marshal() ([]byte, error) {
	return json.Marshal(p)
}

// UnmarshalTaskPayload deserializes a task payload from JSON
func UnmarshalTaskPayload(data []byte) (*TaskPayload, error) {
	var payload TaskPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

// TaskTypeName defines the Asynq task type name
const TaskTypeName = "terraform:execute"

// QueueNames defines the queue names
const (
	QueueCritical = "critical"
	QueueDefault  = "default"
	QueueLow      = "low"
)
