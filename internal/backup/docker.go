package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// The backup runner: restic runs in a short-lived container per command,
// started through the Docker engine the Hub owns. The container mounts the
// repository, the staging area the Hub writes dumps to, and the volumes
// holding Apps' files, which the Hub itself never mounts. It has no
// network, unless its repository is a bucket it reaches over the Internet.

// ResticImage is the restic release the Hub runs, pinned by digest.
const ResticImage = "restic/restic:0.20.0@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a"

// docker is the Docker engine, seen as the Backup module needs it.
type docker struct {
	cli      *client.Client
	instance string
}

// volumeMount mounts a Docker volume (or a folder in one) into the runner.
type volumeMount struct {
	Volume   string
	Subpath  string
	Target   string
	ReadOnly bool
}

// resticResult is what one restic command left: its exit code and output.
type resticResult struct {
	Code   int
	Stdout []byte
	Stderr []byte
	// Stopped says restic was stopped because ctx ended first, as when a
	// destination keeps refusing it and restic keeps retrying.
	Stopped bool
}

// restic exit codes (see docs/research/40-restic.md).
const (
	resticNoRepository = 10
	resticWrongKey     = 12
)

// err describes a failed restic command, or is nil when it succeeded.
func (r resticResult) err(what string) error {
	if r.Code == 0 && !r.Stopped {
		return nil
	}
	msg := strings.TrimSpace(string(r.Stderr))
	if i := strings.LastIndex(msg, "\n"); i >= 0 {
		msg = msg[i+1:]
	}
	if r.Stopped {
		return fmt.Errorf("backup: restic %s did not finish in time: %s", what, msg)
	}
	return fmt.Errorf("backup: restic %s failed (exit code %d): %s", what, r.Code, msg)
}

// runRestic runs restic with args in a fresh container and returns how it
// went; an error means the container could not be run at all. If ctx ends
// first, restic is interrupted and the result says it was Stopped.
// network is "none" or the Docker network to reach the repository on.
func (d *docker) runRestic(ctx context.Context, env []string, mounts []volumeMount, network string, args ...string) (resticResult, error) {
	var res resticResult
	if err := d.ensureImage(ctx, ResticImage); err != nil {
		return res, err
	}
	var ms []mount.Mount
	for _, m := range mounts {
		mt := mount.Mount{Type: mount.TypeVolume, Source: m.Volume, Target: m.Target, ReadOnly: m.ReadOnly,
			VolumeOptions: &mount.VolumeOptions{NoCopy: true, Subpath: m.Subpath}}
		ms = append(ms, mt)
	}
	c, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:      ResticImage,
			Entrypoint: []string{"/usr/bin/restic"},
			Cmd:        args,
			Env:        env,
			Labels:     map[string]string{"ollinone.instance": d.instance, "ollinone.backup": "runner"},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    container.NetworkMode(network),
			SecurityOpt:    []string{"no-new-privileges:true"},
			ReadonlyRootfs: true,
			Tmpfs:          map[string]string{"/tmp": "rw,nosuid,nodev,size=256m"},
			Mounts:         ms,
			LogConfig:      container.LogConfig{Type: "local"},
		},
	})
	if err != nil {
		return res, fmt.Errorf("backup: creating the backup runner: %w", err)
	}
	stop := ctx
	ctx = context.WithoutCancel(ctx)
	defer d.cli.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true})
	wait := d.cli.ContainerWait(ctx, c.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := d.cli.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
		return res, fmt.Errorf("backup: starting the backup runner: %w", err)
	}
	for done := false; !done; {
		select {
		case w := <-wait.Result:
			res.Code = int(w.StatusCode)
			done = true
		case err := <-wait.Error:
			return res, fmt.Errorf("backup: waiting for the backup runner: %w", err)
		case <-stop.Done():
			res.Stopped = true
			stop = context.Background()
			if _, err := d.cli.ContainerKill(ctx, c.ID, client.ContainerKillOptions{Signal: "SIGKILL"}); err != nil {
				return res, fmt.Errorf("backup: stopping the backup runner: %w", err)
			}
		}
	}
	logs, err := d.cli.ContainerLogs(ctx, c.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return res, fmt.Errorf("backup: reading the backup runner's output: %w", err)
	}
	defer logs.Close()
	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, logs); err != nil {
		return res, fmt.Errorf("backup: reading the backup runner's output: %w", err)
	}
	res.Stdout, res.Stderr = stdout.Bytes(), stderr.Bytes()
	return res, nil
}

// ensureImage pulls ref unless the engine has it.
func (d *docker) ensureImage(ctx context.Context, ref string) error {
	if _, err := d.cli.ImageInspect(ctx, ref); err == nil {
		return nil
	}
	pull, err := d.cli.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err == nil {
		err = pull.Wait(ctx)
		pull.Close()
	}
	if err != nil {
		return fmt.Errorf("backup: pulling %s: %w", ref, err)
	}
	return nil
}

// ensureVolume creates the volume called name, labelled as this Hub's,
// or does nothing if it exists.
func (d *docker) ensureVolume(ctx context.Context, name string) error {
	_, err := d.cli.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:   name,
		Driver: "local",
		Labels: map[string]string{"ollinone.instance": d.instance, "ollinone.backup": "repository"},
	})
	return err
}

// createVolume creates a volume of Docker's local driver with these
// options (a bind of a host folder, or a drive or network share Docker
// mounts when a container uses it), replacing any volume of that name.
func (d *docker) createVolume(ctx context.Context, name string, opts map[string]string) error {
	if err := d.removeVolume(ctx, name); err != nil {
		return err
	}
	_, err := d.cli.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:       name,
		Driver:     "local",
		DriverOpts: opts,
		Labels:     map[string]string{"ollinone.instance": d.instance, "ollinone.backup": "destination"},
	})
	return err
}

// removeVolume removes the volume called name, if there is one.
func (d *docker) removeVolume(ctx context.Context, name string) error {
	_, err := d.cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	return nil
}

// platformContainer finds a container of this Hub's platform by its
// Compose service name.
func (d *docker) platformContainer(ctx context.Context, service string) (container.InspectResponse, error) {
	res, err := d.cli.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).
		Add("label", "com.docker.compose.project="+d.instance).
		Add("label", "com.docker.compose.service="+service)})
	if err != nil {
		return container.InspectResponse{}, err
	}
	if len(res.Items) == 0 {
		return container.InspectResponse{}, fmt.Errorf("backup: the platform's %s container is not running", service)
	}
	in, err := d.cli.ContainerInspect(ctx, res.Items[0].ID, client.ContainerInspectOptions{})
	return in.Container, err
}

// hubVolume returns the name of the volume mounted at path in the Hub's
// own container.
func (d *docker) hubVolume(ctx context.Context, path string) (string, error) {
	hub, err := d.platformContainer(ctx, "hub")
	if err != nil {
		return "", err
	}
	for _, m := range hub.Mounts {
		if m.Destination == path && m.Type == mount.TypeVolume {
			return m.Name, nil
		}
	}
	return "", fmt.Errorf("backup: no volume is mounted at %s in the Hub", path)
}

// execIn runs cmd in the platform container of service, feeding it stdin
// (if not nil) and copying its standard output to stdout. It fails when
// the command exits non-zero.
func (d *docker) execIn(ctx context.Context, service string, env, cmd []string, stdin io.Reader, stdout io.Writer) error {
	c, err := d.platformContainer(ctx, service)
	if err != nil {
		return err
	}
	ex, err := d.cli.ExecCreate(ctx, c.ID, client.ExecCreateOptions{
		Cmd: cmd, Env: env, AttachStdin: stdin != nil, AttachStdout: true, AttachStderr: true,
	})
	if err != nil {
		return fmt.Errorf("backup: %s: %w", cmd[0], err)
	}
	att, err := d.cli.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		return fmt.Errorf("backup: %s: %w", cmd[0], err)
	}
	defer att.Close()
	inErr := make(chan error, 1)
	if stdin != nil {
		go func() {
			_, err := io.Copy(att.Conn, stdin)
			if cerr := att.CloseWrite(); err == nil {
				err = cerr
			}
			inErr <- err
		}()
	} else {
		inErr <- nil
	}
	if stdout == nil {
		stdout = io.Discard
	}
	var stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(stdout, &limitedBuffer{&stderr, 64 << 10}, att.Reader); err != nil {
		return fmt.Errorf("backup: %s: %w", cmd[0], err)
	}
	if err := <-inErr; err != nil {
		return fmt.Errorf("backup: feeding %s: %w", cmd[0], err)
	}
	st, err := d.cli.ExecInspect(ctx, ex.ID, client.ExecInspectOptions{})
	if err != nil {
		return fmt.Errorf("backup: %s: %w", cmd[0], err)
	}
	if st.Running {
		return fmt.Errorf("backup: %s still running after its output closed", cmd[0])
	}
	if st.ExitCode != 0 {
		return fmt.Errorf("backup: %s failed (exit code %d): %s", cmd[0], st.ExitCode, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// limitedBuffer keeps the first max bytes written to it and drops the
// rest, so a chatty command cannot fill the Hub's memory.
type limitedBuffer struct {
	b   *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

var errNoSnapshot = errors.New("backup: no such backup")
