package task

import (
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/db"
)

func TestRetryDelayFuncFirstRetryIsNonZero(t *testing.T) {
	payload, err := (&TaskPayload{TaskID: "t1", TaskType: string(db.TaskTypePlan)}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	task := asynq.NewTask(TaskTypeName, payload)
	got := retryDelayFunc(0, nil, task)
	if got <= 0 {
		t.Fatalf("first retry delay = %v, want > 0", got)
	}
	if got != 30*time.Second {
		t.Errorf("first retry delay = %v, want 30s", got)
	}
	if got := retryDelayFunc(1, nil, task); got != 60*time.Second {
		t.Errorf("second retry delay = %v, want 60s", got)
	}
}
