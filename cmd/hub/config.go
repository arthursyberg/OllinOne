package main

import (
	"errors"
	"fmt"
	"net"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/arthursyberg/OllinOne/internal/router"
	"github.com/arthursyberg/OllinOne/internal/sources"
	"github.com/arthursyberg/OllinOne/internal/tunnel"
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
	// OLLINONE_CADDY_ADMIN: Unix socket of Caddy's admin API.
	CaddyAdmin string
	// OLLINONE_CADDY_INTERNAL: where the Hub reaches Caddy's plain-HTTP
	// server inside the Core, to check that a new App answers through its
	// route and to send Apps Notices.
	CaddyInternal string
	// OLLINONE_INSTANCE: the platform's Docker Compose project name, which
	// prefixes the Docker objects the Hub creates for Apps.
	Instance string
	// OLLINONE_APP_DOMAIN: Apps are served at <app>.<domain>. Defaults to
	// the first OLLINONE_HUB_HOSTS entry that is a name, not an address.
	AppDomain string
	// OLLINONE_APP_START_TIMEOUT: how long a new App may take to pass its
	// health check (a Go duration such as 3m).
	AppStartTimeout time.Duration
	// OLLINONE_OFFICIAL_SOURCE and OLLINONE_COMMUNITY_SOURCE: Git URLs of
	// the Sources. They default to the fixed addresses OllinOne publishes
	// them at; "off" leaves a Source out (empty here).
	OfficialSource  string
	CommunitySource string
	// OLLINONE_SOURCES_REFRESH_INTERVAL: how often the Hub fetches the
	// Sources again (a Go duration such as 1h).
	SourcesRefreshInterval time.Duration
	// OLLINONE_SOURCES_CACHE: where Sources are cloned.
	SourcesCache string

	// HubName is the Hub's own name: the first OLLINONE_HUB_HOSTS entry
	// that is a name, not an address. Apps' servers reach the Hub's issuer
	// by it inside the Core.
	HubName string

	// HubUpstream is where Caddy reaches this process: the Hub's Compose
	// service on the platform's network. It is no setting, because a Core
	// keeps the compose.yaml it was installed with when it updates, and older
	// ones set it to a name an App could take (see router.Upstream).
	HubUpstream string
	// OLLINONE_HOME_NETWORKS: comma-separated CIDRs counted as the home
	// network; empty means the default (see internal/homenet).
	HomeNetworks string
	// OLLINONE_TRUSTED_PROXIES: comma-separated host names or IPs whose
	// X-Forwarded-For header is believed (Caddy).
	TrustedProxies []string
	// OLLINONE_CHECK_INTERVAL: how often the Hub checks every App's
	// health and the disk's free space (a Go duration such as 30s).
	CheckInterval time.Duration
	// OLLINONE_PAIRING_CODE_LIFETIME: how long a Pairing code works (a
	// Go duration; five minutes unless a test shortens it).
	PairingCodeLifetime time.Duration
	// OLLINONE_DATA_DISK_PATH: a path on the disk that holds App Data,
	// watched for free space. Every Docker volume of the platform lives
	// on that disk, so the Hub's own backup staging volume will do.
	DataDiskPath string
	// OLLINONE_DISK_ALERT_PERCENT: how full (in percent) that disk may get
	// before an Alert is raised.
	DiskAlertPercent float64
	// OLLINONE_VALKEY_SOCKET: Valkey's Unix socket, where the Hub manages
	// Apps' Redis databases; empty means the Hub offers no Redis.
	ValkeySocket string
	// OLLINONE_VALKEY_PASSWORD_FILE: the password of Valkey's hub user,
	// which Valkey makes on first start.
	ValkeyPasswordFile string
	// OLLINONE_SECRETS_KEY_FILE: the key that encrypts Apps' secrets, made
	// on first start; it must be on the encrypted data disk, outside the
	// Hub's database.
	SecretsKeyFile string
	// OLLINONE_DISK_RECOVERY_KEY_FILE: the data disk's recovery key, left by
	// the Core installer for the Recovery Kit; absent off a Core.
	DiskRecoveryKeyFile string
	// OLLINONE_SSH_KEY_FILE: where the Hub writes the SSH key for repairs,
	// in the Core directory its sshd reads; off a Core, a volume nothing
	// reads.
	SSHKeyFile string
	// OLLINONE_SSH_SETUP_WINDOW: how long after the first Admin is created
	// first-run setup still offers its SSH step, which needs no second
	// factor.
	SSHSetupWindow time.Duration
	// OLLINONE_UPDATE_STATUS_FILE: the Core's update status, written by
	// ollinone-update; absent off a Core.
	UpdateStatusFile string
	// OLLINONE_CLOUDFLARED_IMAGE: the cloudflared image the Hub runs for
	// the Tunnel.
	CloudflaredImage string
	// OLLINONE_PLATFORM_NETWORK: the Docker network the platform's
	// containers share, which cloudflared joins to reach Caddy. Defaults
	// to Compose's name for the hub network, <instance>_hub.
	PlatformNetwork string
	// OLLINONE_TUNNEL_CHECK_TIMEOUT: how long a new tunnel may take to
	// connect to Cloudflare (a Go duration such as 30s).
	TunnelCheckTimeout time.Duration
	// OLLINONE_SETUP_TOKEN_LIFETIME: how long the link that carries the
	// Admin's browser to the Hub through the Tunnel works during first-run
	// setup, or to verify a change of the Tunnel, works (a Go duration;
	// ten minutes unless a test shortens it).
	SetupTokenLifetime time.Duration
	// OLLINONE_TUNNEL_REPAIR_AFTER: how long the Tunnel must be down
	// before Tunnel Repair opens at the Core's own address and an Alert is
	// raised (a Go duration; five minutes unless a test shortens it).
	TunnelRepairAfter time.Duration
	// OLLINONE_BACKUP_KEY_FILE: the backup encryption key, made on first
	// start next to the secrets key; it is in the Recovery Kit.
	BackupKeyFile string
	// OLLINONE_BACKUP_STAGING_DIR: a volume of the Hub's where database
	// dumps wait for the nightly snapshot.
	BackupStagingDir string
	// OLLINONE_BACKUP_AT: the time of day of the nightly backup (HH:MM,
	// the Hub's local time).
	BackupAt string
	// OLLINONE_BACKUP_MAX_AGE: how long the Hub may go without a
	// successful backup before it raises an Alert.
	BackupMaxAge time.Duration
	// OLLINONE_USER_DELETION_GRACE: how long an Admin may undo a User
	// Deletion before the User is erased (24h unless a test shortens it).
	UserDeletionGrace time.Duration
	// OLLINONE_NOTICE_RETRY_MIN: how long the Hub waits before sending an
	// App a notice it did not acknowledge again; the wait doubles at each
	// failure, up to an hour.
	NoticeRetryMin time.Duration
	// OLLINONE_BACKUP_TEST_EVERY: how often each Backup Destination is
	// checked and test-restored from, after the nightly backup.
	BackupTestEvery time.Duration
	// OLLINONE_BACKUP_HOST_FOLDERS: the folders of the Core (comma
	// separated) in which an Admin may pick a folder as a Backup
	// Destination, such as where a drive or share is already mounted.
	BackupHostFolders []string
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
		CaddyAdmin:          get("OLLINONE_CADDY_ADMIN", "/run/caddy-admin/admin.sock"),
		CaddyInternal:       get("OLLINONE_CADDY_INTERNAL", fmt.Sprintf("caddy:%d", router.InternalPort)),
		Instance:            get("OLLINONE_INSTANCE", "ollinone"),
		AppDomain:           get("OLLINONE_APP_DOMAIN", ""),
		OfficialSource:      sourceURL(get("OLLINONE_OFFICIAL_SOURCE", sources.OfficialURL)),
		CommunitySource:     sourceURL(get("OLLINONE_COMMUNITY_SOURCE", sources.CommunityURL)),
		SourcesCache:        get("OLLINONE_SOURCES_CACHE", "/tmp/ollinone-sources"),
		HomeNetworks:        get("OLLINONE_HOME_NETWORKS", ""),
		TrustedProxies:      splitList(get("OLLINONE_TRUSTED_PROXIES", "caddy")),
		DataDiskPath:        get("OLLINONE_DATA_DISK_PATH", "/var/lib/ollinone/backup"),
		ValkeySocket:        get("OLLINONE_VALKEY_SOCKET", "/run/valkey-admin/valkey.sock"),
		ValkeyPasswordFile:  get("OLLINONE_VALKEY_PASSWORD_FILE", "/run/valkey-admin/hub-password"),
		SecretsKeyFile:      get("OLLINONE_SECRETS_KEY_FILE", "/var/lib/ollinone/hub/secrets.key"),
		DiskRecoveryKeyFile: get("OLLINONE_DISK_RECOVERY_KEY_FILE", "/run/ollinone/core/disk-recovery-key"),
		SSHKeyFile:          get("OLLINONE_SSH_KEY_FILE", "/run/ollinone/ssh/authorized_keys"),
		UpdateStatusFile:    get("OLLINONE_UPDATE_STATUS_FILE", "/run/ollinone/core/updates.json"),
		CloudflaredImage:    get("OLLINONE_CLOUDFLARED_IMAGE", tunnel.DefaultImage),
		PlatformNetwork:     get("OLLINONE_PLATFORM_NETWORK", ""),
		BackupKeyFile:       get("OLLINONE_BACKUP_KEY_FILE", "/var/lib/ollinone/hub/backup.key"),
		BackupStagingDir:    get("OLLINONE_BACKUP_STAGING_DIR", "/var/lib/ollinone/backup"),
		BackupAt:            get("OLLINONE_BACKUP_AT", "02:30"),
	}
	if c.PlatformNetwork == "" {
		c.PlatformNetwork = c.Instance + "_hub"
	}
	_, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return c, errors.New("OLLINONE_LISTEN is not a listen address such as :8080")
	}
	c.HubUpstream = router.Upstream("hub", c.PlatformNetwork, port)
	tunnelTimeout, err := time.ParseDuration(get("OLLINONE_TUNNEL_CHECK_TIMEOUT", "30s"))
	if err != nil || tunnelTimeout <= 0 {
		return c, errors.New("OLLINONE_TUNNEL_CHECK_TIMEOUT is not a duration such as 30s")
	}
	c.TunnelCheckTimeout = tunnelTimeout
	setupLifetime, err := time.ParseDuration(get("OLLINONE_SETUP_TOKEN_LIFETIME", "10m"))
	if err != nil || setupLifetime <= 0 {
		return c, errors.New("OLLINONE_SETUP_TOKEN_LIFETIME is not a duration such as 10m")
	}
	c.SetupTokenLifetime = setupLifetime
	repairAfter, err := time.ParseDuration(get("OLLINONE_TUNNEL_REPAIR_AFTER", "5m"))
	if err != nil || repairAfter <= 0 {
		return c, errors.New("OLLINONE_TUNNEL_REPAIR_AFTER is not a duration such as 5m")
	}
	c.TunnelRepairAfter = repairAfter
	timeout, err := time.ParseDuration(get("OLLINONE_APP_START_TIMEOUT", "3m"))
	if err != nil || timeout <= 0 {
		return c, errors.New("OLLINONE_APP_START_TIMEOUT is not a duration such as 3m")
	}
	c.AppStartTimeout = timeout
	interval, err := time.ParseDuration(get("OLLINONE_CHECK_INTERVAL", "30s"))
	if err != nil || interval <= 0 {
		return c, errors.New("OLLINONE_CHECK_INTERVAL is not a duration such as 30s")
	}
	c.CheckInterval = interval
	pairingLifetime, err := time.ParseDuration(get("OLLINONE_PAIRING_CODE_LIFETIME", "5m"))
	if err != nil || pairingLifetime <= 0 {
		return c, errors.New("OLLINONE_PAIRING_CODE_LIFETIME is not a duration such as 5m")
	}
	c.PairingCodeLifetime = pairingLifetime
	refresh, err := time.ParseDuration(get("OLLINONE_SOURCES_REFRESH_INTERVAL", "1h"))
	if err != nil || refresh <= 0 {
		return c, errors.New("OLLINONE_SOURCES_REFRESH_INTERVAL is not a duration such as 1h")
	}
	c.SourcesRefreshInterval = refresh
	sshWindow, err := time.ParseDuration(get("OLLINONE_SSH_SETUP_WINDOW", "1h"))
	if err != nil || sshWindow <= 0 {
		return c, errors.New("OLLINONE_SSH_SETUP_WINDOW is not a duration such as 1h")
	}
	c.SSHSetupWindow = sshWindow
	percent, err := strconv.ParseFloat(get("OLLINONE_DISK_ALERT_PERCENT", "90"), 64)
	if err != nil || percent <= 0 || percent > 100 {
		return c, errors.New("OLLINONE_DISK_ALERT_PERCENT is not a percentage such as 90")
	}
	c.DiskAlertPercent = percent
	maxAge, err := time.ParseDuration(get("OLLINONE_BACKUP_MAX_AGE", "24h"))
	if err != nil || maxAge <= 0 {
		return c, errors.New("OLLINONE_BACKUP_MAX_AGE is not a duration such as 24h")
	}
	c.BackupMaxAge = maxAge
	grace, err := time.ParseDuration(get("OLLINONE_USER_DELETION_GRACE", "24h"))
	if err != nil || grace <= 0 {
		return c, errors.New("OLLINONE_USER_DELETION_GRACE is not a duration such as 24h")
	}
	c.UserDeletionGrace = grace
	retry, err := time.ParseDuration(get("OLLINONE_NOTICE_RETRY_MIN", "30s"))
	if err != nil || retry <= 0 {
		return c, errors.New("OLLINONE_NOTICE_RETRY_MIN is not a duration such as 30s")
	}
	c.NoticeRetryMin = retry
	testEvery, err := time.ParseDuration(get("OLLINONE_BACKUP_TEST_EVERY", "168h"))
	if err != nil || testEvery <= 0 {
		return c, errors.New("OLLINONE_BACKUP_TEST_EVERY is not a duration such as 168h")
	}
	c.BackupTestEvery = testEvery
	for _, f := range splitList(get("OLLINONE_BACKUP_HOST_FOLDERS", "/media,/mnt")) {
		if !path.IsAbs(f) || path.Clean(f) != f || f == "/" {
			return c, errors.New("OLLINONE_BACKUP_HOST_FOLDERS holds a folder that is not a full path, such as /mnt")
		}
		c.BackupHostFolders = append(c.BackupHostFolders, f)
	}
	for _, h := range c.HubHosts {
		if net.ParseIP(h) == nil {
			c.HubName = h
			break
		}
	}
	if c.AppDomain == "" {
		c.AppDomain = c.HubName
	}
	if c.DatabaseURL == "" {
		return c, errors.New("OLLINONE_DATABASE_URL is required")
	}
	if len(c.HubHosts) == 0 {
		return c, errors.New("OLLINONE_HUB_HOSTS is empty")
	}
	if c.HubName == "" {
		c.HubName = c.HubHosts[0]
	}
	return c, nil
}

// sourceURL turns a Source setting into its URL: "off" means none.
func sourceURL(v string) string {
	if strings.EqualFold(v, "off") {
		return ""
	}
	return v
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
