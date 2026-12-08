package main

import (
	"errors"
	"strings"
)

// config is the Hub's configuration, read from OLLINONE_* environment
// variables.
type config struct {
	// OLLINONE_DATABASE_URL: the Hub's own PostgreSQL (required).
	DatabaseURL string
	// OLLINONE_LISTEN: plain-HTTP listen address, reached only by Caddy.
	Listen string
	// OLLINONE_HUB_HOSTS: comma-separated addresses the Hub is served at.
	HubHosts []string
	// OLLINONE_CADDY_ADMIN: base URL of Caddy's admin API.
	CaddyAdmin string
	// OLLINONE_HUB_UPSTREAM: where Caddy reaches this process.
	HubUpstream string
	// OLLINONE_PKI_DIR: volume shared with Caddy for the root CA files.
	PKIDir string
	// OLLINONE_HOME_NETWORKS: comma-separated CIDRs counted as the home
	// network; empty means the default (see internal/homenet).
	HomeNetworks string
	// OLLINONE_TRUSTED_PROXIES: comma-separated host names or IPs whose
	// X-Forwarded-For header is believed (Caddy).
	TrustedProxies []string
	// OLLINONE_DISK_RECOVERY_KEY_FILE: the data disk's recovery key, left by
	// the Core installer for the Recovery Kit; absent off a Core.
	DiskRecoveryKeyFile string
	// OLLINONE_UPDATE_STATUS_FILE: the Core's update status, written by
	// ollinone-update; absent off a Core.
	UpdateStatusFile string
}

func loadConfig(getenv func(string) string) (config, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	c := config{
		DatabaseURL:         get("OLLINONE_DATABASE_URL", ""),
		Listen:              get("OLLINONE_LISTEN", ":8080"),
		HubHosts:            splitList(get("OLLINONE_HUB_HOSTS", "hub.home.arpa")),
		CaddyAdmin:          strings.TrimRight(get("OLLINONE_CADDY_ADMIN", "http://caddy:2019"), "/"),
		HubUpstream:         get("OLLINONE_HUB_UPSTREAM", "hub:8080"),
		PKIDir:              get("OLLINONE_PKI_DIR", "/pki"),
		HomeNetworks:        get("OLLINONE_HOME_NETWORKS", ""),
		TrustedProxies:      splitList(get("OLLINONE_TRUSTED_PROXIES", "caddy")),
		DiskRecoveryKeyFile: get("OLLINONE_DISK_RECOVERY_KEY_FILE", "/run/ollinone/core/disk-recovery-key"),
		UpdateStatusFile:    get("OLLINONE_UPDATE_STATUS_FILE", "/run/ollinone/core/updates.json"),
	}
	if c.DatabaseURL == "" {
		return c, errors.New("OLLINONE_DATABASE_URL is required")
	}
	if len(c.HubHosts) == 0 {
		return c, errors.New("OLLINONE_HUB_HOSTS is empty")
	}
	return c, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
