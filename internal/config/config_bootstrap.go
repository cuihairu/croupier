package config

import (
	"gopkg.in/yaml.v3"
)

type BootstrapDataConfig struct {
	BaseDir string `json:"baseDir,omitempty" yaml:"baseDir,omitempty"`
}

func (c *BootstrapDataConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain BootstrapDataConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		BaseDir string `yaml:"BaseDir,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.BaseDir == "" {
		decoded.BaseDir = compat.BaseDir
	}
	*c = BootstrapDataConfig(decoded)
	return nil
}

type DescriptorConfig struct {
	Dir string `json:"dir,omitempty" yaml:"dir,omitempty"`
	// SchemaDiffWarn toggles schema compatibility warnings at registration (on by default): breaking
	// schema changes are written as registration warnings and returned to the agent in RegisterResponse.warnings,
	// without blocking registration. Only an explicit false disables it.
	SchemaDiffWarn *bool `json:"schemaDiffWarn,omitempty" yaml:"schemaDiffWarn,omitempty"`
}

// SchemaDiffWarnEnabled returns the effective value (nil defaults to enabled).
func (c *DescriptorConfig) SchemaDiffWarnEnabled() bool {
	return c.SchemaDiffWarn == nil || *c.SchemaDiffWarn
}

func (c *DescriptorConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain DescriptorConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}

	var compat struct {
		Dir string `yaml:"Dir,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}

	if decoded.Dir == "" {
		decoded.Dir = compat.Dir
	}

	*c = DescriptorConfig(decoded)
	return nil
}

type SchemasConfig struct {
	Dir string `json:"dir,omitempty" yaml:"dir,omitempty"`
}

func (c *SchemasConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain SchemasConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}

	var compat struct {
		Dir string `yaml:"Dir,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}

	if decoded.Dir == "" {
		decoded.Dir = compat.Dir
	}

	*c = SchemasConfig(decoded)
	return nil
}
