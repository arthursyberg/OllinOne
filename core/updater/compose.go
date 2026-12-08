package updater

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Compose is the Platform of a real Core: the Compose project in
// /opt/ollinone, driven with the docker-compose command.
type Compose struct {
	// Command runs Compose, such as ["docker-compose"] or ["docker", "compose"].
	Command []string
	// Project, Dir and File name the Compose project, its directory (where
	// .env lives) and its compose file.
	Project, Dir, File string
	// Env is the environment Compose runs with. Image variables in it are
	// ignored: the Release being started sets them.
	Env []string
	// DatabaseDump is where SaveHubDatabase keeps the Hub's database.
	DatabaseDump string
	// Wait is how long the platform has to become healthy.
	Wait time.Duration
	// Log receives what Compose prints.
	Log io.Writer
}

// The Hub's database, as deploy/compose.yaml sets it up.
const (
	hubDatabase = "hub"
	hubDBUser   = "hub"
)

func (c *Compose) Pull(ctx context.Context, images map[string]string) error {
	services := make([]string, 0, len(images))
	for s := range images {
		services = append(services, s)
	}
	_, err := c.run(ctx, images, nil, nil, append([]string{"pull", "--quiet"}, services...)...)
	return err
}

func (c *Compose) SaveHubDatabase(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(c.DatabaseDump), 0o700); err != nil {
		return err
	}
	tmp := c.DatabaseDump + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	// The running Release's images: exec only needs the service running.
	_, err = c.run(ctx, nil, nil, f, postgres("pg_dump --username "+hubDBUser+" --format custom "+hubDatabase)...)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, c.DatabaseDump)
}

func (c *Compose) Start(ctx context.Context, images map[string]string) error {
	_, err := c.run(ctx, images, nil, nil, c.up()...)
	return err
}

func (c *Compose) Rollback(ctx context.Context, images map[string]string) error {
	dump, err := os.ReadFile(c.DatabaseDump)
	if err != nil {
		return fmt.Errorf("the saved Hub database: %w", err)
	}
	steps := []struct {
		stdin []byte
		args  []string
	}{
		// The previous PostgreSQL, without the Hub writing to it.
		{nil, []string{"up", "--detach", "--wait", "--no-build", "postgres"}},
		{nil, []string{"stop", "hub"}},
		{nil, postgres("psql --username " + hubDBUser + " --dbname postgres --set ON_ERROR_STOP=1" +
			" --command 'DROP DATABASE IF EXISTS " + hubDatabase + " WITH (FORCE)'" +
			" --command 'CREATE DATABASE " + hubDatabase + " OWNER " + hubDBUser + "'")},
		{dump, postgres("pg_restore --username " + hubDBUser + " --dbname " + hubDatabase + " --exit-on-error")},
		{nil, c.up()},
	}
	for _, s := range steps {
		if _, err := c.run(ctx, images, s.stdin, nil, s.args...); err != nil {
			return err
		}
	}
	return nil
}

// postgres runs a command in the postgres container as the Hub's role,
// which signs in with the password the container was started with.
func postgres(command string) []string {
	return []string{"exec", "-T", "postgres", "sh", "-c", `PGPASSWORD="$POSTGRES_PASSWORD" exec ` + command}
}

func (c *Compose) up() []string {
	return []string{"up", "--detach", "--wait", "--wait-timeout", strconv.Itoa(int(c.Wait.Seconds())),
		"--no-build", "--remove-orphans"}
}

// run runs one Compose command with the images of a Release set (images
// nil: the environment's own) and returns the error with Compose's output.
func (c *Compose) run(ctx context.Context, images map[string]string, stdin []byte, stdout io.Writer, args ...string) (string, error) {
	full := append(append([]string{}, c.Command[1:]...), "--project-name", c.Project, "--project-directory", c.Dir)
	if c.File != "" {
		full = append(full, "--file", c.File)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, c.Command[0], full...)
	cmd.Env = c.env(images)
	var out bytes.Buffer
	logw := io.Writer(&out)
	if c.Log != nil {
		logw = io.MultiWriter(&out, c.Log)
	}
	cmd.Stderr = logw
	cmd.Stdout = logw
	if stdout != nil {
		cmd.Stdout = stdout
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s %s: %w: %s", c.Command[0], args[0], err, lastLines(out.String(), 15))
	}
	return out.String(), nil
}

func (c *Compose) env(images map[string]string) []string {
	if images == nil {
		return c.Env
	}
	imageVars := map[string]bool{}
	for _, v := range Services {
		imageVars[v] = true
	}
	env := make([]string, 0, len(c.Env)+len(images))
	for _, kv := range c.Env {
		k, _, _ := strings.Cut(kv, "=")
		if !imageVars[k] {
			env = append(env, kv)
		}
	}
	for service, image := range images {
		env = append(env, Services[service]+"="+image)
	}
	return env
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
