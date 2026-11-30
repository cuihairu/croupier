package provision

import (
	"fmt"
	"net/url"
	"strings"
	"text/template"
)

// ProvisionLabelKey is the agent self-registration label key (the registration wait matches on this label —
// the agent's AgentID is decided by the agent itself and is not the terraform instance_id, so it must be
// associated via a provisioning-run-specific label, see the package comment §self-registration).
const ProvisionLabelKey = "croupier-provisioned"

// CloudInitOptions is the cloud-init rendering input.
type CloudInitOptions struct {
	// HubAddr is the hub address the agent dials (host:port).
	HubAddr string
	// BootstrapToken is the agent registration token (sensitive).
	BootstrapToken string
	// AgentInstallURL is the agent install script URL; empty skips the install (config only).
	AgentInstallURL string
	// RunID is the provisioning run id; injected into the agent as the ProvisionLabelKey label for the registration wait.
	RunID string
	// Extra is the custom snippet appended to runcmd (one line per entry).
	Extra string
}

// shellMetachars is the cloud-init runcmd injection primitives: command substitution ($()/backticks), command
// separators (;), pipes (|), chaining/background (&), redirection (<>), subshell (()). cloud-init
// evaluates string-form runcmd entries with sh -c, so these characters turn an entry into an arbitrary shell,
// hence per-line rejection (C-002). List form [ cmd, arg ] bypasses the shell and is only constrained by the command whitelist.
const shellMetachars = "`$;|&<>()"

// shellInterpTokens is the commands evaluated as interpreters: evaluating a string with -c/-e is an injection
// carrier (both list [ sh, -c, '...' ] and string sh -c '...' bypass the metachar check).
var shellInterpTokens = map[string]bool{
	"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true,
	"csh": true, "ash": true, "python": true, "python2": true, "python3": true,
	"perl": true, "php": true, "ruby": true, "node": true, "nodejs": true,
}

// evalFlags is the interpreter switches that "evaluate the next argument as a script" (-c/-e and combinations).
func hasEvalFlag(line string) bool {
	for _, tok := range strings.Fields(line) {
		tok = strings.TrimRight(tok, ",]")
		switch tok {
		case "-c", "-e", "-ec", "-ce", "-lc", "-cl", "--command":
			return true
		}
	}
	return false
}

// firstCommand extracts the command token of a runcmd entry: list form [ cmd, args ] takes the first element,
// string form takes the first whitespace-separated field.
func firstCommand(line string) string {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "[") {
		inner := strings.TrimSpace(strings.TrimPrefix(line, "["))
		if idx := strings.Index(inner, ","); idx >= 0 {
			return strings.TrimSpace(inner[:idx])
		}
		return inner
	}
	if fields := strings.Fields(line); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

// validateCloudInitExtraLine validates one runcmd line. Empty lines are skipped; lines containing shell metachars,
// starting with '-' (YAML nesting), or with "interpreter + eval flag" injection are rejected.
func validateCloudInitExtraLine(line string) error {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	if strings.HasPrefix(line, "-") {
		return fmt.Errorf("provision: cloudInitExtra line must not start with '-': %q", line)
	}
	if strings.ContainsAny(line, shellMetachars) {
		return fmt.Errorf("provision: cloudInitExtra line contains shell metacharacters: %q", line)
	}
	if shellInterpTokens[firstCommand(line)] && hasEvalFlag(line) {
		return fmt.Errorf("provision: cloudInitExtra line invokes shell interpreter with eval flag: %q", line)
	}
	return nil
}

// validateCloudInitExtra validates the whole CloudInitExtra (line by line).
func validateCloudInitExtra(extra string) error {
	for _, line := range strings.Split(extra, "\n") {
		if err := validateCloudInitExtraLine(line); err != nil {
			return err
		}
	}
	return nil
}

// validateAgentInstallURL validates the agent install script URL. When non-empty it must be an http(s) URL
// without whitespace/control chars (newlines break the cloud-init YAML; whitespace splits shell words).
// Shell metachars (;|&$`() etc.) are themselves neutralized by shellSingleQuote quoting at the render boundary,
// so they are not rejected here; only the URL shape is enforced (#673).
func validateAgentInstallURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return r <= ' ' || r == 0x7f
	}) >= 0 {
		return fmt.Errorf("provision: agentInstallUrl must not contain whitespace or control chars: %q", raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("provision: agentInstallUrl must be an http(s) URL: %q", raw)
	}
	return nil
}

// shellSingleQuote wraps a string into a single-quoted shell literal ('...'), with embedded single quotes
// escaped by closing the quote, backslash-escaping it, and reopening the quote. Used to pass the URL as a single argument into a sh -c script to prevent command injection.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// renderCloudInit renders the cloud-config text: writes /etc/croupier/agent.yaml (hub address +
// bootstrap token + provisioning label), downloads and installs the agent, enables the service. cloud-init goes
// into user_data via base64encode, so the content never lands in terraform state (the sensitive token only appears
// in instance user data, not in the provision_runs table). Extra is validated per line against shell injection
// (C-002) and errors on invalid input (already caught at the Validate boundary; this is defense in depth).
func renderCloudInit(o CloudInitOptions) (string, error) {
	if err := validateCloudInitExtra(o.Extra); err != nil {
		return "", err
	}
	if err := validateAgentInstallURL(o.AgentInstallURL); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("#cloud-config\n")
	b.WriteString("write_files:\n")
	b.WriteString("  - path: /etc/croupier/agent.yaml\n")
	b.WriteString("    content: |\n")
	fmt.Fprintf(&b, "      hubAddr: %s\n", o.HubAddr)
	fmt.Fprintf(&b, "      bootstrapToken: %s\n", o.BootstrapToken)
	if o.RunID != "" {
		fmt.Fprintf(&b, "      labels:\n        %s: %s\n", ProvisionLabelKey, o.RunID)
	}
	b.WriteString("runcmd:\n")
	if o.AgentInstallURL != "" {
		installCmd := fmt.Sprintf(
			"curl -fsSL %s -o /tmp/croupier-agent-install.sh && bash /tmp/croupier-agent-install.sh",
			shellSingleQuote(o.AgentInstallURL),
		)
		fmt.Fprintf(&b, "  - [ sh, -c, '%s' ]\n",
			strings.ReplaceAll(installCmd, "'", "''"))
	}
	if o.Extra != "" {
		for _, line := range strings.Split(o.Extra, "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				fmt.Fprintf(&b, "  - %s\n", line)
			}
		}
	}
	return b.String(), nil
}

// TemplateVars is the common variables of provider templates (referenced as var.xxx inside HCL).
type TemplateVars struct {
	Region       string
	InstanceType string
	Image        string
	DiskSizeGB   int
	UserData     string
	Count        int
	NamePrefix   string
}

// templates is each provider's main.tf template. Variable blocks are unified; resources are named per provider
// (alicloud_instance/tencentcloud_instance/aws_instance/hcloud_server),
// with instance_id(s) + ip(s) outputs for the orchestration registration wait and adoption. Templates only declare resources;
// credentials all go through provider env vars (ALICLOUD_ACCESS_KEY_ID etc.), never into the template.
var templates = map[Provider]string{
	ProviderAliyun: `variable "region" {}
variable "instance_type" {}
variable "image" { default = "" }
variable "disk_size" { default = 40 }
variable "user_data" { default = "" }
variable "count" { default = 1 }
variable "name_prefix" { default = "croupier" }

provider "alicloud" {
  region = var.region
}

resource "alicloud_security_group" "node" {
  count = 1
  name  = "${var.name_prefix}-sg"
  description = "croupier provisioned node (managed by croupier)"
  tags = { managed-by = "croupier" }
}

resource "alicloud_instance" "node" {
  count           = var.count
  instance_type   = var.instance_type
  image_id        = var.image
  system_disk_category = "cloud_efficiency"
  system_disk_size     = var.disk_size
  security_groups = alicloud_security_group.node[*].id
  user_data       = base64encode(var.user_data)
  instance_name   = "${var.name_prefix}-${count.index}"
  tags = { managed-by = "croupier" }
}

output "instance_id" { value = alicloud_instance.node[*].id }
output "public_ip"   { value = alicloud_instance.node[*].public_ip }
`,

	ProviderTencent: `variable "region" {}
variable "instance_type" {}
variable "image" { default = "" }
variable "disk_size" { default = 50 }
variable "user_data" { default = "" }
variable "count" { default = 1 }
variable "name_prefix" { default = "croupier" }

provider "tencentcloud" {
  region = var.region
}

resource "tencentcloud_instance" "node" {
  count           = var.count
  instance_type   = var.instance_type
  image_id        = var.image
  system_disk_type = "CLOUD_PREMIUM"
  system_disk_size = var.disk_size
  user_data       = base64encode(var.user_data)
  instance_name   = "${var.name_prefix}-${count.index}"
  tags = { managed-by = "croupier" }
}

output "instance_id" { value = tencentcloud_instance.node[*].id }
output "public_ip"   { value = tencentcloud_instance.node[*].public_ip }
`,

	ProviderAWS: `variable "region" {}
variable "instance_type" {}
variable "image" { default = "" }
variable "disk_size" { default = 20 }
variable "user_data" { default = "" }
variable "count" { default = 1 }
variable "name_prefix" { default = "croupier" }

provider "aws" {
  region = var.region
}

resource "aws_instance" "node" {
  count         = var.count
  ami           = var.image
  instance_type = var.instance_type
  user_data     = var.user_data
  root_block_device {
    volume_size = var.disk_size
  }
  tags = {
    Name       = "${var.name_prefix}-${count.index}"
    managed-by = "croupier"
  }
}

output "instance_id" { value = aws_instance.node[*].id }
output "public_ip"   { value = aws_instance.node[*].public_ip }
`,

	ProviderHetzner: `variable "region" {}
variable "instance_type" {}
variable "image" { default = "ubuntu-24.04" }
variable "disk_size" { default = 20 }
variable "user_data" { default = "" }
variable "count" { default = 1 }
variable "name_prefix" { default = "croupier" }

provider "hcloud" {}

resource "hcloud_server" "node" {
  count       = var.count
  name        = "${var.name_prefix}-${count.index}"
  server_type = var.instance_type
  image       = var.image
  location    = var.region
  user_data   = var.user_data
  labels = {
    managed-by = "croupier"
  }
}

output "instance_id" { value = hcloud_server.node[*].id }
output "public_ip"   { value = hcloud_server.node[*].ipv4_address }
`,
}

// renderTemplate renders the provider's main.tf. The template is pure HCL (no Go template placeholders);
// variable values are injected via apply -var (passing TemplateVars as vars is only for validation/documentation; actual values
// are passed by Runner.Apply as TF_VAR_*/-var). cloud-init is not embedded via the template — it is passed
// as the user_data variable at apply time, keeping the sensitive token out of the workdir main.tf.
func renderTemplate(p Provider, req Request) (string, error) {
	tpl, ok := templates[p]
	if !ok {
		return "", fmt.Errorf("provision: unsupported provider %q", p)
	}
	// Only checks that the template parses (value injection happens at apply; the template itself is static).
	if _, err := template.New("main.tf").Parse(tpl); err != nil {
		return "", fmt.Errorf("provision: parse template for %s: %w", p, err)
	}
	_ = TemplateVars{
		Region: req.Region, InstanceType: req.Spec.InstanceType, Image: req.Spec.Image,
		DiskSizeGB: req.Spec.DiskSizeGB, Count: req.Count,
		NamePrefix: "croupier-" + req.GameID + "-" + req.Env,
	}
	return tpl, nil
}
