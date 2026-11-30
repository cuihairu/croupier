package provision

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-exec/tfexec"
)

// Runner abstracts the terraform/tofu lifecycle. Production uses TfexecRunner;
// tests use FakeRunner on the same path (real provider needs credentials + binary, see package docs).
type Runner interface {
	// Init runs terraform init in workDir (downloads provider plugins).
	Init(ctx context.Context, workDir string) error
	// Apply runs terraform apply in workDir, vars injected as TF_VAR_*; returns apply output.
	Apply(ctx context.Context, workDir string, vars map[string]string) (map[string]string, error)
	// Destroy runs terraform destroy in workDir (reclaims resources, prevents drift).
	Destroy(ctx context.Context, workDir string) error
}

// TfexecRunner drives the binary (tofu or terraform) via hashicorp terraform-exec.
type TfexecRunner struct {
	// ExecPath is the binary path (e.g. /usr/local/bin/tofu).
	ExecPath string
}

// NewTfexecRunner constructs a TfexecRunner.
func NewTfexecRunner(execPath string) *TfexecRunner {
	return &TfexecRunner{ExecPath: execPath}
}

func (r *TfexecRunner) newTF(workDir string) (*tfexec.Terraform, error) {
	return tfexec.NewTerraform(workDir, r.ExecPath)
}

// Init implements Runner.
func (r *TfexecRunner) Init(ctx context.Context, workDir string) error {
	tf, err := r.newTF(workDir)
	if err != nil {
		return fmt.Errorf("provision: new terraform in %s: %w", workDir, err)
	}
	return tf.Init(ctx)
}

// Apply implements Runner.
func (r *TfexecRunner) Apply(ctx context.Context, workDir string, vars map[string]string) (map[string]string, error) {
	tf, err := r.newTF(workDir)
	if err != nil {
		return nil, fmt.Errorf("provision: new terraform in %s: %w", workDir, err)
	}
	opts := make([]tfexec.ApplyOption, 0, len(vars))
	for k, v := range vars {
		assignment, err := tfVarAssignment(k, v)
		if err != nil {
			return nil, fmt.Errorf("provision: var %s: %w", k, err)
		}
		opts = append(opts, tfexec.Var(assignment))
	}
	if err := tf.Apply(ctx, opts...); err != nil {
		return nil, fmt.Errorf("provision: apply in %s: %w", workDir, err)
	}
	out, err := tf.Output(ctx)
	if err != nil {
		return nil, fmt.Errorf("provision: output in %s: %w", workDir, err)
	}
	res := make(map[string]string, len(out))
	for k, v := range out {
		res[k] = string(v.Value)
	}
	return res, nil
}

// numericTFVars are template variables declared as number; others are strings.
// Terraform parses -var as HCL: a bare string with #/newline/colon fails or becomes
// invalid HCL (#658). Numbers stay bare, strings are encoded as HCL strings.
var numericTFVars = map[string]bool{
	"count":     true,
	"disk_size": true,
}

// tfVarAssignment generates a -var assignment. Numbers must be bare HCL numbers;
// strings must be HCL strings (strconv.Quote produces a quoted/escaped expression,
// so multi-line YAML/# comments do not change HCL parsing).
func tfVarAssignment(key, value string) (string, error) {
	if numericTFVars[key] {
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return "", fmt.Errorf("must be a number, got %q", value)
		}
		return key + "=" + value, nil
	}
	return key + "=" + strconv.Quote(value), nil
}

// Destroy implements Runner.
func (r *TfexecRunner) Destroy(ctx context.Context, workDir string) error {
	tf, err := r.newTF(workDir)
	if err != nil {
		return fmt.Errorf("provision: new terraform in %s: %w", workDir, err)
	}
	return tf.Destroy(ctx)
}
