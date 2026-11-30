package provision

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestRenderCloudInit_ContainsTokenAndHub(t *testing.T) {
	out, err := renderCloudInit(CloudInitOptions{
		HubAddr:         "hub.example.com:19090",
		BootstrapToken:  "secret-token-abc",
		AgentInstallURL: "https://dl.example.com/agent.sh",
		Extra:           "[ systemctl, enable, --now, croupier-agent ]",
	})
	require.NoError(t, err)
	assert.Contains(t, out, "#cloud-config")
	assert.Contains(t, out, "hubAddr: hub.example.com:19090")
	assert.Contains(t, out, "bootstrapToken: secret-token-abc")
	assert.Contains(t, out, "https://dl.example.com/agent.sh")
	assert.Contains(t, out, "croupier-agent")
}

func TestRenderCloudInit_NoInstallURLSkipsDownload(t *testing.T) {
	out, err := renderCloudInit(CloudInitOptions{HubAddr: "h:1", BootstrapToken: "t"})
	require.NoError(t, err)
	assert.NotContains(t, out, "curl")
	assert.Contains(t, out, "bootstrapToken: t")
}

// C-002: CloudInitExtra injection surface validation. Metacharacters ($()/;/|/&/redirection/subshell)
// plus "interpreter + eval flag" injections are rejected line by line; legal commands and the safe list form pass.
func TestValidateCloudInitExtra_RejectsInjection(t *testing.T) {
	cases := []string{
		"$(rm -rf /)",             // command substitution
		"`rm -rf /`",              // backtick substitution
		"curl x | bash",           // pipe
		"curl x; rm -rf /",        // command separator
		"curl x && rm -rf /",      // chaining
		"curl x > /etc/passwd",    // redirection
		"(rm -rf /)",              // subshell
		"[ sh, -c, 'rm -rf /' ]",  // list-form interpreter eval
		"sh -c 'rm -rf /'",        // string-form interpreter eval
		"bash -e 'curl x | bash'", // interpreter eval
		"- rm -rf /",              // YAML nesting
	}
	for _, c := range cases {
		t.Run(c, func(t *testing.T) {
			err := validateCloudInitExtra(c)
			require.Error(t, err, "should reject: %s", c)
		})
	}
	// Line-by-line validation: one illegal line in a multi-line value is rejected.
	err := validateCloudInitExtra("curl x -o /tmp/y\n; rm -rf /\n")
	require.Error(t, err)
}

func TestValidateCloudInitExtra_AllowsSafe(t *testing.T) {
	cases := []string{
		"[ systemctl, enable, --now, croupier-agent ]",
		"curl -fsSL https://dl.example.com/agent.sh -o /tmp/a.sh",
		"bash /tmp/croupier-agent-install.sh",
		"systemctl enable --now croupier-agent",
		"mkdir -p /etc/croupier",
		"",       // empty line skipped
		"  \n  ", // whitespace-only line skipped
	}
	for _, c := range cases {
		t.Run(c, func(t *testing.T) {
			require.NoError(t, validateCloudInitExtra(c), "should allow: %q", c)
		})
	}
}

func TestRenderCloudInit_RejectsInjectionExtra(t *testing.T) {
	_, err := renderCloudInit(CloudInitOptions{
		HubAddr:        "h:1",
		BootstrapToken: "t",
		Extra:          "curl x; rm -rf /",
	})
	require.Error(t, err)
}

// #673: AgentInstallURL validation - reject whitespace/control chars and bad schemes; shell
// metacharacters are neutralized by the render-boundary single quotes (see TestRenderCloudInit_SingleQuotesInstallURL).
func TestValidateAgentInstallURL_RejectsBad(t *testing.T) {
	cases := []string{
		"https://dl.example.com/agent.sh; rm -rf /", // whitespace word-split
		"https://dl.example.com/agent.sh  --extra",  // whitespace word-split
		"https://dl.example.com/agent.sh # comment", // whitespace+comment
		"https://dl.example.com/agent.sh\nrm -rf /", // newline breaks YAML
		"file:///etc/passwd",
		"ftp://dl.example.com/agent.sh",
		"javascript:alert(1)",
	}
	for _, c := range cases {
		t.Run(c, func(t *testing.T) {
			err := validateAgentInstallURL(c)
			require.Error(t, err, "should reject: %q", c)
		})
	}
}

func TestValidateAgentInstallURL_AllowsSafe(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"https://dl.example.com/agent.sh",
		"http://10.0.0.5:8080/install",
		"https://dl.example.com/install?token=abc-123&x=1",
		"https://dl.example.com/agent.sh?ver=1.2.3&src=croupier",
		"https://dl.example.com/agent.sh;echo%20pwned", // metacharacters will be neutralized by render quotes
		"https://dl.example.com/$(id).sh",
		"https://dl.example.com/agent.sh`id`",
		"https://dl.example.com/agent.sh|bash",
		"https://dl.example.com/agent.sh'x",
	}
	for _, c := range cases {
		t.Run(c, func(t *testing.T) {
			require.NoError(t, validateAgentInstallURL(c), "should allow: %q", c)
		})
	}
}

func TestRenderCloudInit_RejectsInjectionInstallURL(t *testing.T) {
	_, err := renderCloudInit(CloudInitOptions{
		HubAddr:         "h:1",
		BootstrapToken:  "t",
		AgentInstallURL: "https://dl.example.com/agent.sh rm -rf /", // whitespace rejected
	})
	require.Error(t, err)
}

// #673: the rendered output wraps the URL as a single-quoted shell literal (an embedded ' is
// escaped as '\'), so metacharacters become literals and do not change sh -c script parsing.
func TestRenderCloudInit_SingleQuotesInstallURL(t *testing.T) {
	out, err := renderCloudInit(CloudInitOptions{
		HubAddr:         "h:1",
		BootstrapToken:  "t",
		AgentInstallURL: "https://dl.example.com/agent.sh;echo%20pwned",
	})
	require.NoError(t, err)
	// A single quote embedded in a YAML single-quoted string must be escaped as '' (otherwise cloud-config is invalid).
	assert.Contains(t, out, "[ sh, -c, 'curl -fsSL '")
	assert.Contains(t, out, "''https://dl.example.com/agent.sh;echo%20pwned''")
	assert.Contains(t, out, "-o /tmp/croupier-agent-install.sh && bash /tmp/croupier-agent-install.sh' ]")
}

// Regression: nested single quotes inside a YAML single-quoted string produced invalid cloud-config (the
// whole runcmd block lost). Now the shell script is assembled via shellSingleQuote into one string, then
// escaped by doubling embedded single quotes and embedded in [ sh, -c, ... ]; the cloud-config must be
// YAML-parseable and the parsed-back shell command must match the pre-render one (embedded ' semantics).
func TestRenderCloudInit_InstallURLCmdIsValidYAML(t *testing.T) {
	cases := []string{
		"https://dl.example.com/agent.sh",
		"https://dl.example.com/agent.sh;echo%20pwned",
		"https://dl.example.com/agent.sh'x",
		"https://dl.example.com/$(id).sh",
		"https://dl.example.com/agent.sh`id`",
		"https://dl.example.com/agent.sh|bash",
	}
	for _, url := range cases {
		t.Run(url, func(t *testing.T) {
			out, err := renderCloudInit(CloudInitOptions{
				HubAddr:         "h:1",
				BootstrapToken:  "t",
				AgentInstallURL: url,
			})
			require.NoError(t, err)

			var doc struct {
				Runcmd [][]string `yaml:"runcmd"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(out), &doc), "cloud-config must be valid YAML")
			require.Len(t, doc.Runcmd, 1)
			require.Len(t, doc.Runcmd[0], 3)
			require.Equal(t, "sh", doc.Runcmd[0][0])
			require.Equal(t, "-c", doc.Runcmd[0][1])
			require.Equal(t,
				"curl -fsSL "+shellSingleQuote(url)+" -o /tmp/croupier-agent-install.sh && bash /tmp/croupier-agent-install.sh",
				doc.Runcmd[0][2],
			)
		})
	}
}

// #658: tfVarAssignment encodes string variables as HCL strings (strconv.Quote), so multi-line
// cloud-init YAML/#cloud-config comments are no longer parsed by terraform as HCL; numeric variables
// (count/disk_size) stay bare numbers; non-numeric values error.
func TestTfVarAssignment(t *testing.T) {
	// user_data (multi-line, with # comments) must be encoded as a valid HCL string.
	ud := "#cloud-config\nwrite_files:\n  - path: /etc/x\n"
	got, err := tfVarAssignment("user_data", ud)
	require.NoError(t, err)
	require.Equal(t, "user_data="+strconv.Quote(ud), got)

	// Numeric variables stay bare numbers.
	got, err = tfVarAssignment("count", "2")
	require.NoError(t, err)
	require.Equal(t, "count=2", got)
	got, err = tfVarAssignment("disk_size", "40")
	require.NoError(t, err)
	require.Equal(t, "disk_size=40", got)

	// Ordinary string variables are encoded too (region has no special chars, unaffected).
	got, err = tfVarAssignment("region", "us-east-1")
	require.NoError(t, err)
	require.Equal(t, `region="us-east-1"`, got)

	// Non-numeric value for a numeric variable errors.
	_, err = tfVarAssignment("count", "abc")
	require.Error(t, err)
}

// Each provider template must contain a provider block, the matching resource, user_data injection,
// and an instance_id output. This is the ground truth for render correctness (no cloud credentials to
// apply; real apply verification is logged as a post-deployment manual item).
func TestRenderTemplate_PerProviderResources(t *testing.T) {
	cases := []struct {
		p        Provider
		resource string
	}{
		{ProviderAliyun, "alicloud_instance"},
		{ProviderTencent, "tencentcloud_instance"},
		{ProviderAWS, "aws_instance"},
		{ProviderHetzner, "hcloud_server"},
	}
	req := Request{
		Region:         "test-region",
		Count:          2,
		Spec:           Spec{InstanceType: "t3.small"},
		GameID:         "demo",
		Env:            "prod",
		HubAddr:        "hub:19090",
		BootstrapToken: "tok",
	}
	for _, c := range cases {
		t.Run(string(c.p), func(t *testing.T) {
			main, err := renderTemplate(c.p, req)
			require.NoError(t, err)
			assert.Contains(t, main, "variable \"region\"")
			assert.Contains(t, main, c.resource)
			assert.Contains(t, main, "user_data")
			assert.Contains(t, main, "instance_id")
			assert.Contains(t, main, "var.name_prefix") // value injected via apply vars
		})
	}
}

func TestRenderTemplate_UnknownProvider(t *testing.T) {
	_, err := renderTemplate("gcp", Request{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported provider")
}

func TestRenderTemplate_Base64Aliyun(t *testing.T) {
	main, err := renderTemplate(ProviderAliyun, Request{Region: "cn-hangzhou", Count: 1, Spec: Spec{InstanceType: "ecs.s6"}, GameID: "g", Env: "e", HubAddr: "h", BootstrapToken: "t"})
	require.NoError(t, err)
	assert.Contains(t, main, "base64encode(var.user_data)")
}

func TestValidate_Matrix(t *testing.T) {
	base := func() *Request {
		return &Request{
			Provider: ProviderAWS,
			Region:   "us-east-1",
			Count:    1,
			Spec:     Spec{InstanceType: "t3.micro"},
			GameID:   "demo",
			Env:      "prod",
		}
	}
	t.Run("valid defaults policy direct", func(t *testing.T) {
		req, err := Validate(base())
		require.NoError(t, err)
		assert.Equal(t, PolicyDirect, req.Policy)
		assert.Equal(t, defaultDiskGB, req.Spec.DiskSizeGB)
	})
	t.Run("ticket policy kept", func(t *testing.T) {
		r := base()
		r.Policy = PolicyTicket
		req, err := Validate(r)
		require.NoError(t, err)
		assert.Equal(t, PolicyTicket, req.Policy)
	})
	t.Run("missing provider", func(t *testing.T) {
		r := base()
		r.Provider = ""
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("bad provider", func(t *testing.T) {
		r := base()
		r.Provider = "gcp"
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("missing region", func(t *testing.T) {
		r := base()
		r.Region = ""
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("count zero", func(t *testing.T) {
		r := base()
		r.Count = 0
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("count over cap", func(t *testing.T) {
		r := base()
		r.Count = maxCountPerRequest + 1
		_, err := Validate(r)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "count must be <=")
	})
	t.Run("count at cap", func(t *testing.T) {
		r := base()
		r.Count = maxCountPerRequest
		_, err := Validate(r)
		require.NoError(t, err)
	})
	t.Run("missing instance type", func(t *testing.T) {
		r := base()
		r.Spec.InstanceType = ""
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("missing game", func(t *testing.T) {
		r := base()
		r.GameID = ""
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("bad policy", func(t *testing.T) {
		r := base()
		r.Policy = "chaos"
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("cloudInitExtra injection rejected", func(t *testing.T) {
		r := base()
		r.CloudInitExtra = "curl x; rm -rf /"
		_, err := Validate(r)
		require.Error(t, err)
	})
	t.Run("cloudInitExtra safe allowed", func(t *testing.T) {
		r := base()
		r.CloudInitExtra = "[ systemctl, enable, --now, croupier-agent ]"
		_, err := Validate(r)
		require.NoError(t, err)
	})
}

func TestNewRunID(t *testing.T) {
	a, b := NewRunID(), NewRunID()
	assert.NotEqual(t, a, b)
	assert.True(t, strings.HasPrefix(a, "prov-"))
}
