package executor

import (
	"testing"

	"github.com/zhu327/tfengine/internal/db"
)

func TestGetProviderType(t *testing.T) {
	tests := []struct {
		name         string
		templateDir  string
		expectedType string
	}{
		{
			name:         "AWS EC2 template",
			templateDir:  "execution/aws/ec2",
			expectedType: "aws",
		},
		{
			name:         "Aliyun VPC template",
			templateDir:  "execution/aliyun/vpc",
			expectedType: "aliyun",
		},
		{
			name:         "Tencent CVM template",
			templateDir:  "discovery/tencent/cvm",
			expectedType: "tencent",
		},
		{
			name:         "Huawei ECS template",
			templateDir:  "execution/huawei/ecs",
			expectedType: "huawei",
		},
		{
			name:         "Kingsoft template",
			templateDir:  "execution/kingsoft/instance",
			expectedType: "kingsoft",
		},
		{
			name:         "Volcano template",
			templateDir:  "discovery/volcano/compute",
			expectedType: "volcano",
		},
		{
			name:         "Invalid format - single part",
			templateDir:  "aws",
			expectedType: "aws", // fallback
		},
		{
			name:         "Invalid format - empty",
			templateDir:  "",
			expectedType: "aws", // fallback
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task := &db.TfTask{
				ID:          "test-task-id",
				TemplateDir: tt.templateDir,
			}

			result := getProviderType(task)
			if result != tt.expectedType {
				t.Errorf("getProviderType() = %v, want %v", result, tt.expectedType)
			}
		})
	}
}
