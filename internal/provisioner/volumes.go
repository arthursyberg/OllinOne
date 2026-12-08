package provisioner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// DockerVolumes keeps Apps' file-storage areas in Docker volumes, on the
// Core's encrypted data disk. Each carries the labels App Lifecycle puts
// on an App's other Docker objects (ollinone.instance and ollinone.app),
// but App Lifecycle never removes volumes: they are App Data.
type DockerVolumes struct {
	cli      *client.Client
	instance string

	// sizes caches what VolumeSizes measured last, since Docker walks
	// every volume to measure it.
	mu       sync.Mutex
	sizes    map[string]int64
	measured time.Time
}

// sizesFresh is how long VolumeSizes reuses a measurement.
const sizesFresh = time.Minute

// NewDockerVolumes returns DockerVolumes for the Hub whose platform is the
// Docker Compose project instance. It talks to the Docker engine named by
// the usual DOCKER_* environment variables.
func NewDockerVolumes(instance string) (*DockerVolumes, error) {
	if instance == "" {
		return nil, errors.New("provisioner: the platform's instance name is not set")
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("provisioner: docker: %w", err)
	}
	return &DockerVolumes{cli: cli, instance: instance}, nil
}

// Close releases the Docker client.
func (v *DockerVolumes) Close() error { return v.cli.Close() }

// VolumeName is <instance>-<the name names gives the area>, unique per
// App and area.
func (v *DockerVolumes) VolumeName(appID, storage string) string {
	_, n := names(appID, storage)
	return v.instance + "-" + n
}

// CreateVolume creates the volume, or does nothing if it exists. The
// first container to mount an empty volume copies in what its image holds
// at that path, owner and permissions included, so an App whose image
// makes the folder for its own user can write there.
func (v *DockerVolumes) CreateVolume(ctx context.Context, name, appID string) error {
	_, err := v.cli.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:   name,
		Driver: "local",
		Labels: map[string]string{"ollinone.instance": v.instance, "ollinone.app": appID},
	})
	return err
}

// VolumeExists reports whether the volume exists.
func (v *DockerVolumes) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, err := v.cli.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// RemoveVolume removes the volume and everything in it, if it exists.
func (v *DockerVolumes) RemoveVolume(ctx context.Context, name string) error {
	_, err := v.cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: true})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// VolumeSizes returns the disk each of this Hub's volumes takes, as
// measured within the last minute. Docker measures them all at once, which
// takes a moment on a full disk.
func (v *DockerVolumes) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.sizes != nil && time.Since(v.measured) < sizesFresh {
		return v.sizes, nil
	}
	du, err := v.cli.DiskUsage(ctx, client.DiskUsageOptions{Volumes: true, Verbose: true})
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, vol := range du.Volumes.Items {
		if vol.Labels["ollinone.instance"] != v.instance || vol.UsageData == nil || vol.UsageData.Size < 0 {
			continue
		}
		out[vol.Name] = vol.UsageData.Size
	}
	v.sizes, v.measured = out, time.Now()
	return out, nil
}
