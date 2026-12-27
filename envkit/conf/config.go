package conf

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/util"
	"github.com/mateothegreat/go-config/config"
	"github.com/mateothegreat/go-config/plugins/sources"
	"github.com/mateothegreat/go-multilog/multilog"
)

// Config is the global configuration for the application.
var (
	Config      *BaseConfig
	SearchPaths = []string{".envkit", "../.envkit", "../../.envkit", "~/.config/envkit"}
)

// BaseConfig is the base configuration for the application.
// Packages and Dotfiles are loaded separately to avoid circular imports.
type BaseConfig struct {
	Debug        bool             `yaml:"debug"        env:"DEBUG"         env-default:"false"`
	Verbose      bool             `yaml:"verbose"      env:"VERBOSE"       env-default:"false"                   required:"false"`
	LogLevel     string           `yaml:"logLevel"     env:"LOG_LEVEL"     env-default:"info"`
	PackagesPath string           `yaml:"packagesPath" env:"PACKAGES_PATH" env-default:"~/.config/envkit/packages.yaml" required:"false"`
	DotfilesPath string           `yaml:"dotfilesPath" env:"DOTFILES_PATH" env-default:"~/.config/envkit/dotfiles.yaml" required:"false"`
	Packages     *packages.Config `yaml:"packages"     env:"PACKAGES"                                            required:"false"`
	Dotfiles     *dotfiles.Config `yaml:"dotfiles"     env:"DOTFILES"                                            required:"false"`
	Auth         *Auth            `yaml:"auth,omitempty" required:"false"`
}

// Auth is the authentication for the config.
type Auth struct {
	Key string  `yaml:"key,omitempty" required:"false"`
	Env AuthEnv `yaml:"env,omitempty" required:"false"`
}

// AuthEnv is the environment variables for the authentication.
type AuthEnv struct {
	Username string `yaml:"username,omitempty"`
	Password string `yaml:"password,omitempty"`
}

// Init initializes the global configuration from ~/.config/envkit/config.yaml.
// Pass true to enable debug mode.
func Init(debug ...bool) {
	enableDebug := len(debug) > 0 && debug[0]
	if Config != nil {
		if enableDebug {
			Config.Debug = true
		}
		return
	}

	cfg, err := Load(util.ExpandTilde("~/.config/envkit/config.yaml"), enableDebug)
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	Config = cfg

	multilog.Debug("conf", "configuration loaded", map[string]interface{}{
		"packagesPath": Config.PackagesPath,
		"dotfilesPath": Config.DotfilesPath,
		"debug":        Config.Debug,
		"verbose":      Config.Verbose,
		"logLevel":     Config.LogLevel,
	})
}

// Load reads the base configuration from configPath and optionally loads and
// validates the packages and dotfiles configurations when present.
func Load(configPath string, debug bool) (*BaseConfig, error) {
	cfg := &BaseConfig{}

	err := config.LoadWithPlugins(
		config.FromYAML(yamlOpts(configPath)),
		config.FromEnv(sources.EnvOpts{}),
	).Build(cfg)
	if err != nil {
		return nil, fmt.Errorf("load base config %s: %w", configPath, err)
	}
	if debug {
		cfg.Debug = true
	}

	if err := loadOptionalPackages(cfg); err != nil {
		return nil, err
	}
	if err := loadOptionalDotfiles(cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}

// yamlOpts builds YAML source options that read exactly the file at path.
// The go-config source only reads files found via Paths+Filename, so the
// file's directory is passed as the sole search path.
func yamlOpts(path string) sources.YAMLOpts {
	return sources.YAMLOpts{
		Paths:    []string{filepath.Dir(path)},
		Filename: filepath.Base(path),
	}
}

func loadOptionalPackages(cfg *BaseConfig) error {
	if path := util.ExpandTilde(cfg.PackagesPath); path != "" {
		_, err := os.Stat(path)
		switch {
		case err == nil:
			pkgs := &packages.Config{}
			if err := config.LoadWithPlugins(
				config.FromYAML(yamlOpts(path)),
				config.FromEnv(sources.EnvOpts{}),
			).Build(pkgs); err != nil {
				return fmt.Errorf("load packages config %s: %w", path, err)
			}
			cfg.Packages = pkgs
		case errors.Is(err, os.ErrNotExist):
			multilog.Debug("conf", "optional packages config not found, skipping", map[string]interface{}{
				"path": path,
			})
		default:
			return fmt.Errorf("stat packages config %s: %w", path, err)
		}
	}

	if cfg.Packages != nil {
		if err := cfg.Packages.Validate(); err != nil {
			return fmt.Errorf("invalid packages config: %w", err)
		}
	}
	return nil
}

func loadOptionalDotfiles(cfg *BaseConfig) error {
	if path := util.ExpandTilde(cfg.DotfilesPath); path != "" {
		_, err := os.Stat(path)
		switch {
		case err == nil:
			dots := &dotfiles.Config{}
			if err := config.LoadWithPlugins(
				config.FromYAML(yamlOpts(path)),
				config.FromEnv(sources.EnvOpts{}),
			).Build(dots); err != nil {
				return fmt.Errorf("load dotfiles config %s: %w", path, err)
			}
			cfg.Dotfiles = dots
		case errors.Is(err, os.ErrNotExist):
			multilog.Debug("conf", "optional dotfiles config not found, skipping", map[string]interface{}{
				"path": path,
			})
		default:
			return fmt.Errorf("stat dotfiles config %s: %w", path, err)
		}
	}

	if cfg.Dotfiles != nil {
		if err := cfg.Dotfiles.Validate(); err != nil {
			return fmt.Errorf("invalid dotfiles config: %w", err)
		}
	}
	return nil
}
