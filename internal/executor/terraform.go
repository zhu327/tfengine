package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	tfexec "github.com/hashicorp/terraform-exec/tfexec"
	tfjson "github.com/hashicorp/terraform-json"
)

// TerraformExecutor wraps terraform-exec with proper configuration
type TerraformExecutor struct {
	binaryPath string
	pluginDir  string
}

// NewTerraformExecutor creates a new terraform executor
func NewTerraformExecutor(binaryPath, pluginDir string) *TerraformExecutor {
	return &TerraformExecutor{
		binaryPath: binaryPath,
		pluginDir:  pluginDir,
	}
}

// NewTerraform initializes a new Terraform instance for a workspace
func (e *TerraformExecutor) NewTerraform(workDir string) (*tfexec.Terraform, error) {
	tf, err := tfexec.NewTerraform(workDir, e.binaryPath)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize terraform: %w", err)
	}

	// Note: TF_IN_AUTOMATION and TF_INPUT should be set at the process level
	// (e.g., in Dockerfile or worker startup) rather than via SetEnv()
	// as terraform-exec v0.24.0+ prevents manual setting of well-known TF env vars

	return tf, nil
}

// Init runs terraform init with proper flags
func (e *TerraformExecutor) Init(ctx context.Context, tf *tfexec.Terraform) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	// Redirect stdout and stderr
	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	// Build init options
	initOpts := []tfexec.InitOption{
		tfexec.Upgrade(false),
	}

	// Add plugin dir if specified
	// Note: GetPlugins option was removed in Terraform 0.15+
	// Plugin dir alone is sufficient for custom plugin locations
	if e.pluginDir != "" {
		initOpts = append(initOpts, tfexec.PluginDir(e.pluginDir))
	}

	// Run init
	err := tf.Init(ctx, initOpts...)

	// Combine stdout and stderr
	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform init failed: %w\n%s", err, output)
	}

	return output, nil
}

// Plan runs terraform plan with proper flags
func (e *TerraformExecutor) Plan(ctx context.Context, tf *tfexec.Terraform, planFile string) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	// Run plan
	hasChanges, err := tf.Plan(ctx, tfexec.Out(planFile))

	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform plan failed: %w\n%s", err, output)
	}

	if hasChanges {
		output += "\n[INFO] Plan has changes"
	} else {
		output += "\n[INFO] No changes detected"
	}

	return output, nil
}

// Apply runs terraform apply with proper flags
func (e *TerraformExecutor) Apply(ctx context.Context, tf *tfexec.Terraform, planFile string) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	var err error
	if planFile != "" {
		// Apply with plan file
		err = tf.Apply(ctx, tfexec.DirOrPlan(planFile))
	} else {
		// Apply without plan file (auto-approve)
		err = tf.Apply(ctx)
	}

	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform apply failed: %w\n%s", err, output)
	}

	return output, nil
}

// Destroy runs terraform destroy with proper flags
func (e *TerraformExecutor) Destroy(ctx context.Context, tf *tfexec.Terraform) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	// Run destroy with auto-approve
	err := tf.Destroy(ctx)

	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform destroy failed: %w\n%s", err, output)
	}

	return output, nil
}

// Refresh runs terraform refresh
func (e *TerraformExecutor) Refresh(ctx context.Context, tf *tfexec.Terraform) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	err := tf.Refresh(ctx)

	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform refresh failed: %w\n%s", err, output)
	}

	return output, nil
}

// Output runs terraform output and returns the output map and stderr logs.
// Sensitive values are redacted and stdout JSON is discarded so it never enters task logs.
func (e *TerraformExecutor) Output(ctx context.Context, tf *tfexec.Terraform) (map[string]interface{}, string, error) {
	var stderr bytes.Buffer

	tf.SetStdout(io.Discard)
	tf.SetStderr(&stderr)

	outputs, err := tf.Output(ctx)

	logs := stderr.String()

	if err != nil {
		return nil, logs, fmt.Errorf("terraform output failed: %w\n%s", err, logs)
	}

	// Convert outputs to map; never persist or log sensitive values.
	result := make(map[string]interface{})
	for name, output := range outputs {
		if output.Sensitive {
			result[name] = map[string]interface{}{
				"value":     nil,
				"type":      output.Type,
				"sensitive": true,
				"redacted":  true,
			}
			continue
		}
		result[name] = map[string]interface{}{
			"value":     output.Value,
			"type":      output.Type,
			"sensitive": output.Sensitive,
		}
	}

	return result, logs, nil
}

// ShowPlan reads a saved plan as structured Terraform JSON.
func (e *TerraformExecutor) ShowPlan(ctx context.Context, tf *tfexec.Terraform, planFile string) (*tfjson.Plan, error) {
	var stderr bytes.Buffer
	tf.SetStdout(io.Discard)
	tf.SetStderr(&stderr)

	plan, err := tf.ShowPlanFile(ctx, planFile)
	if err != nil {
		return nil, fmt.Errorf("terraform show plan failed: %w\n%s", err, stderr.String())
	}
	return plan, nil
}

// Show runs terraform show to get the plan in human-readable format
func (e *TerraformExecutor) Show(ctx context.Context, tf *tfexec.Terraform, planFile string) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	var err error
	if planFile != "" {
		_, err = tf.ShowPlanFile(ctx, planFile)
	} else {
		_, err = tf.Show(ctx)
	}

	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform show failed: %w\n%s", err, output)
	}

	return output, nil
}

// Validate runs terraform validate
func (e *TerraformExecutor) Validate(ctx context.Context, tf *tfexec.Terraform) (string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	tf.SetStdout(&stdout)
	tf.SetStderr(&stderr)

	_, err := tf.Validate(ctx)

	output := stdout.String() + stderr.String()

	if err != nil {
		return output, fmt.Errorf("terraform validate failed: %w\n%s", err, output)
	}

	return output, nil
}

// CaptureOutput is a helper to capture terraform output
type OutputCapture struct {
	stdout bytes.Buffer
	stderr bytes.Buffer
}

// NewOutputCapture creates a new output capture
func NewOutputCapture() *OutputCapture {
	return &OutputCapture{}
}

// GetStdout returns the captured stdout
func (o *OutputCapture) GetStdout() io.Writer {
	return &o.stdout
}

// GetStderr returns the captured stderr
func (o *OutputCapture) GetStderr() io.Writer {
	return &o.stderr
}

// GetOutput returns the combined output
func (o *OutputCapture) GetOutput() string {
	return o.stdout.String() + o.stderr.String()
}

// IsStateLockError checks if an error is a state lock error
func IsStateLockError(err error) bool {
	if err == nil {
		return false
	}
	errStr := strings.ToLower(err.Error())
	return strings.Contains(errStr, "state lock") ||
		strings.Contains(errStr, "state is locked") ||
		strings.Contains(errStr, "lock acquire")
}

// IsContextCancelledError checks if an error is due to context cancellation
func IsContextCancelledError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
