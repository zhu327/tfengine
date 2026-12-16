package executor

import (
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
)

func boolPtr(v bool) *bool { return &v }

func TestValidateDiscoveryPlan(t *testing.T) {
	tests := []struct {
		name    string
		plan    *tfjson.Plan
		wantErr bool
	}{
		{
			name: "data read only is allowed",
			plan: &tfjson.Plan{
				Complete: boolPtr(true),
				ResourceChanges: []*tfjson.ResourceChange{
					{
						Address: "data.aws_vpcs.all",
						Mode:    tfjson.DataResourceMode,
						Change:  &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionRead}},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "managed resource create is rejected",
			plan: &tfjson.Plan{
				Complete: boolPtr(true),
				ResourceChanges: []*tfjson.ResourceChange{
					{
						Address: "terraform_data.bad",
						Mode:    tfjson.ManagedResourceMode,
						Change:  &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionCreate}},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "managed resource no-op is rejected",
			plan: &tfjson.Plan{
				Complete: boolPtr(true),
				ResourceChanges: []*tfjson.ResourceChange{
					{
						Address: "terraform_data.existing",
						Mode:    tfjson.ManagedResourceMode,
						Change:  &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionNoop}},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "data source update is rejected",
			plan: &tfjson.Plan{
				Complete: boolPtr(true),
				ResourceChanges: []*tfjson.ResourceChange{
					{
						Address: "data.aws_vpc.main",
						Mode:    tfjson.DataResourceMode,
						Change:  &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionUpdate}},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "deferred changes are rejected",
			plan: &tfjson.Plan{
				Complete:        boolPtr(true),
				DeferredChanges: []*tfjson.DeferredResourceChange{{}},
			},
			wantErr: true,
		},
		{
			name:    "incomplete plan is rejected",
			plan:    &tfjson.Plan{Complete: boolPtr(false)},
			wantErr: true,
		},
		{
			name:    "nil plan is rejected",
			plan:    nil,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDiscoveryPlan(tt.plan)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateDiscoveryPlan() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestIsTerraformStateFile(t *testing.T) {
	stateJSON := []byte(
		`{"version":4,"terraform_version":"1.6.0","serial":1,"lineage":"abc","outputs":{},"resources":[]}`,
	)
	tests := []struct {
		name     string
		fileName string
		content  []byte
		want     bool
	}{
		{"default state", "terraform.tfstate", []byte("{}"), true},
		{"backup state", "terraform.tfstate.backup", []byte("{}"), true},
		{"custom local backend name with state content", "state.json", stateJSON, true},
		{"custom tfstate extension", "custom.tfstate", []byte("not json"), true},
		{"normal json config", "main.tf.json", []byte(`{"resource":{}}`), false},
		{"normal output json", "result.json", []byte(`{"outputs":{"a":{"value":1}}}`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTerraformStateFile(tt.fileName, tt.content); got != tt.want {
				t.Errorf("isTerraformStateFile(%q) = %v, want %v", tt.fileName, got, tt.want)
			}
		})
	}
}

func TestStateFilesEqual(t *testing.T) {
	a := map[string][]byte{"terraform.tfstate": []byte("state-a")}
	if !stateFilesEqual(a, map[string][]byte{"terraform.tfstate": []byte("state-a")}) {
		t.Error("identical state maps should be equal")
	}
	if stateFilesEqual(a, map[string][]byte{"terraform.tfstate": []byte("state-b")}) {
		t.Error("different state content should not be equal")
	}
	if stateFilesEqual(a, nil) {
		t.Error("missing state should not equal existing state")
	}
}

func TestPrimaryStateFilesIgnoresBackup(t *testing.T) {
	states := map[string][]byte{
		"terraform.tfstate":        []byte("current"),
		"terraform.tfstate.backup": []byte("backup"),
	}
	primary := primaryStateFiles(states)
	if _, ok := primary["terraform.tfstate.backup"]; ok {
		t.Error("backup state should not be treated as primary state")
	}
	if string(primary["terraform.tfstate"]) != "current" {
		t.Errorf("primary state = %q, want current", primary["terraform.tfstate"])
	}
	if got := primaryStateFiles(map[string][]byte{"terraform.tfstate.backup": []byte("only-backup")}); len(got) != 0 {
		t.Errorf("backup-only state should be empty, got %#v", got)
	}
}

func TestIsDiscoveryExcludedArtifact(t *testing.T) {
	stateJSON := []byte(`{"version":4,"terraform_version":"1.6.0","lineage":"abc"}`)
	tests := []struct {
		name     string
		fileName string
		content  []byte
		want     bool
	}{
		{"default state", "terraform.tfstate", []byte("x"), true},
		{"custom state name detected by content", "state.json", stateJSON, true},
		{"plan file", "tf.plan", []byte("plan"), true},
		{"result file", "result.json", []byte(`{"a":1}`), false},
		{"config file", "main.tf", []byte("output {}"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isDiscoveryExcludedArtifact(tt.fileName, tt.content); got != tt.want {
				t.Errorf("isDiscoveryExcludedArtifact(%q) = %v, want %v", tt.fileName, got, tt.want)
			}
		})
	}
}

func TestProviderTypeFromTemplateDir(t *testing.T) {
	tests := map[string]string{
		"./execution/aws/ec2":      "aws",
		"execution/aws/ec2":        "aws",
		"discovery/aliyun/vpc":     "aliyun",
		"execution/tencent/cvm/v2": "tencent",
		"invalid":                  "aws",
	}
	for templateDir, want := range tests {
		if got := providerTypeFromTemplateDir(templateDir); got != want {
			t.Errorf("providerTypeFromTemplateDir(%q) = %q, want %q", templateDir, got, want)
		}
	}
}
