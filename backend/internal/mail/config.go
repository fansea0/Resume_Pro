package mail

import (
	"fmt"
	stdmail "net/mail"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Enabled     bool
	Host        string
	Port        int
	Username    string
	Password    string
	FromAddress string
	FromName    string
	StartTLS    bool
	Timeout     time.Duration
}

// LoadConfigFromEnv 默认关闭邮件能力；仅启用时校验 SMTP 配置。
func LoadConfigFromEnv() (Config, error) {
	enabled, err := envBool("MAIL_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	if !enabled {
		return Config{}, nil
	}
	cfg := Config{
		Enabled:     true,
		Host:        strings.TrimSpace(os.Getenv("MAIL_SMTP_HOST")),
		Username:    strings.TrimSpace(os.Getenv("MAIL_SMTP_USERNAME")),
		Password:    os.Getenv("MAIL_SMTP_PASSWORD"),
		FromAddress: strings.TrimSpace(os.Getenv("MAIL_FROM_ADDRESS")),
		FromName:    strings.TrimSpace(os.Getenv("MAIL_FROM_NAME")),
		Timeout:     30 * time.Second,
	}
	if cfg.Host == "" {
		return Config{}, fmt.Errorf("MAIL_SMTP_HOST is required")
	}
	cfg.Port, err = strconv.Atoi(strings.TrimSpace(os.Getenv("MAIL_SMTP_PORT")))
	if err != nil || cfg.Port <= 0 || cfg.Port > 65535 {
		return Config{}, fmt.Errorf("MAIL_SMTP_PORT must be an integer between 1 and 65535")
	}
	address, err := stdmail.ParseAddress(cfg.FromAddress)
	if err != nil || address.Address != cfg.FromAddress {
		return Config{}, fmt.Errorf("MAIL_FROM_ADDRESS must be a valid email address")
	}
	if strings.ContainsAny(cfg.FromName, "\r\n\x00") {
		return Config{}, fmt.Errorf("MAIL_FROM_NAME must not contain control characters")
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		return Config{}, fmt.Errorf("MAIL_SMTP_USERNAME and MAIL_SMTP_PASSWORD must be configured together")
	}
	cfg.StartTLS, err = envBool("MAIL_SMTP_STARTTLS", true)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func envBool(key string, fallback bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "":
		return fallback, nil
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be a boolean", key)
	}
}
