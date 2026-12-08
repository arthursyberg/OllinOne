# Docker Engine Go SDK (tickets #8, #11, #14, #25)

Sources: module source `github.com/moby/moby/client@v0.6.3`, `github.com/moby/moby/api@v1.57.0` (proxy.golang.org, 2026-11-13); local daemon 29.9.3 (API 1.56).
The snippet below was **run** against the local daemon (pull by digest, internal network, hardened container, health → healthy, logs) – works.

## Which module

- `github.com/docker/docker` is frozen at `v28.5.2+incompatible` (2025-11). Moby v29+ split into Go modules:
  - `github.com/moby/moby/client` **v0.6.3** (go 1.24 ✓) – the client
  - `github.com/moby/moby/api` **v1.57.0** (go 1.24 ✓) – types: `api/types/container`, `api/types/network`, `api/types/mount`, `api/pkg/stdcopy`
- Use the moby modules. The API is **different** from old docker/docker examples on the web: every call takes an `XxxOptions` struct and returns an `XxxResult` struct (e.g. `ContainerCreate(ctx, client.ContainerCreateOptions{...}) (client.ContainerCreateResult, error)`; `ContainerStart(ctx, id, client.ContainerStartOptions{})`; `ContainerInspect(...).Container.State`). Option types live in package `client`, not `container`.
- `client.New(client.FromEnv)` (`NewClientWithOpts` is deprecated). Version negotiation is automatic (MaxAPIVersion 1.57, Min 1.40; daemon 1.56 is fine).
- Hub in a container: mount `/var/run/docker.sock`; `DOCKER_HOST` honoured by `FromEnv`.

## Verified snippet

```go
import (
    "github.com/moby/moby/api/pkg/stdcopy"
    "github.com/moby/moby/api/types/container"
    "github.com/moby/moby/api/types/network"
    "github.com/moby/moby/client"
)
cli, _ := client.New(client.FromEnv); defer cli.Close()

// Pull by digest (images are digest-pinned by the Package Validator)
img := "busybox@sha256:a7dbc319…289ec"
pull, err := cli.ImagePull(ctx, img, client.ImagePullOptions{})
err = pull.Wait(ctx); pull.Close()          // Wait drains progress JSON and surfaces stream errors
// (pull.JSONMessages(ctx) is an iter.Seq2 for progress UI)

// Per-App network
nw, _ := cli.NetworkCreate(ctx, "ollinone-app-"+appID, client.NetworkCreateOptions{
    Driver: "bridge", Internal: true, Labels: map[string]string{"ollinone.app": appID}})
cli.NetworkConnect(ctx, nw.ID, client.NetworkConnectOptions{Container: caddyContainerID})   // Caddy joins

// Hardened container
c, _ := cli.ContainerCreate(ctx, client.ContainerCreateOptions{
    Name: "ollinone-app-" + appID + "-web",
    Config: &container.Config{
        Image: img, User: "65534:65534", Env: env, Labels: labels,
        Healthcheck: &container.HealthConfig{
            Test: []string{"CMD", "wget", "-q", "-O-", "http://127.0.0.1:8080/health"},
            Interval: 10 * time.Second, Timeout: 3 * time.Second, Retries: 3, StartPeriod: 30 * time.Second},
    },
    HostConfig: &container.HostConfig{
        CapDrop:        []string{"ALL"},
        ReadonlyRootfs: true,
        SecurityOpt:    []string{"no-new-privileges:true"},
        Tmpfs:          map[string]string{"/tmp": "rw,noexec,nosuid,size=64m"},
        Mounts:         []mount.Mount{{Type: mount.TypeBind, Source: appDataDir, Target: "/data"}}, // writable paths → App Data
        RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
        Resources:      container.Resources{Memory: 512 << 20, PidsLimit: ptr(int64(512))},
        LogConfig:      container.LogConfig{Type: "local", Config: map[string]string{"max-size": "10m"}},
        // Privileged false (default); no PortBindings; NetworkMode left default and set via NetworkingConfig
    },
    NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
        "ollinone-app-" + appID: {Aliases: []string{"web"}}}},
})
cli.ContainerStart(ctx, c.ID, client.ContainerStartOptions{})

// Health
ins, _ := cli.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
st := ins.Container.State // st.Running, st.Status; st.Health may be nil if no healthcheck
if st.Health != nil && st.Health.Status == container.Healthy { … }   // Starting/Healthy/Unhealthy

// Logs (non-TTY → multiplexed; must demux)
rc, _ := cli.ContainerLogs(ctx, c.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: "200", Timestamps: true})
stdcopy.StdCopy(stdoutW, stderrW, rc); rc.Close()

to := 10
cli.ContainerStop(ctx, c.ID, client.ContainerStopOptions{Timeout: &to})
cli.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true})
cli.NetworkRemove(ctx, nw.ID, client.NetworkRemoveOptions{})

// Find by label (rollback / reconcile)
cli.ContainerList(ctx, client.ContainerListOptions{All: true,
    Filters: make(client.Filters).Add("label", "ollinone.app="+appID)}) // .Items []container.Summary
```
Also available: `cli.Events(ctx, client.EventsListOptions{...})` (health_status events → Alerts), `ImageInspect`, `NetworkInspect`, `ContainerRestart`, `ContainerWait`. Not-found errors: `cerrdefs.IsNotFound(err)` with `cerrdefs "github.com/containerd/errdefs"` (a dependency of the client). Mount types: `github.com/moby/moby/api/types/mount`.

## Gotchas

- **Internal networks block egress to the internet.** `Internal: true` = no default route; App can only talk to peers (Caddy, its own containers, DB servers if connected). Good for isolation; but Apps needing outbound internet (feeds, SMTP…) won't work. Decision: internal by default (safer, matches spec), or a normal bridge (egress allowed; still isolated from other Apps since only its containers + Caddy join). Could become a manifest flag later. Caddy still reaches the App because it is attached to the network.
- **No host ports**: never set `PortBindings`/`PublishAllPorts`. Only Caddy publishes 80/443.
- **DB reachability**: shared PostgreSQL/Redis must be reachable from App networks: `NetworkConnect` the postgres and redis containers into each App network (alias `postgres`, `redis`), or a dedicated "db" network per App. Isolation then relies on credentials (spec allows this). Hub itself must be on a separate network with them.
- `ReadonlyRootfs` breaks images that write to `/tmp`, `/run`, `/var/cache` → always add tmpfs for `/tmp` and `/run`; declared writable paths → bind mounts into App Data.
- Bind mounts: the source path is a **host** path. If the Hub runs in a container, it must know the host path of App Data (mount it at the same path inside the Hub, e.g. `/var/lib/ollinone` both sides) – or use named volumes (`mount.TypeVolume`) and let Docker manage location (then backups need the volume path).
- `User:` many images run as root by default; with `CapDrop ALL` root in the container still can't chown/bind <1024. Expect App Packages to listen on >1024. Image's own `USER` applies if we leave `User` empty – don't force 65534 blindly or file-storage ownership breaks; instead chown App Data dirs to the image's uid (inspect `ImageInspect(...).Config.User`) or declare uid in manifest.
- Healthcheck `CMD` needs the binary inside the image (wget/curl). Alternative: Hub does the HTTP health check itself over the App network (Hub joins it) using the manifest's port+path – no dependency on image contents. Recommend Hub-side probing; Docker healthcheck optional.
- Container names must be unique per daemon → include a random suffix in tests (conventions).
- `ImagePull` by digest: `repo@sha256:…`; the image then has no tag; refer to it by the same digest string in `Config.Image`. Pull error appears only while reading the stream → always `Wait`.
- Logs with `Tty: true` are not multiplexed (don't StdCopy them). Use `local` log driver with size cap so a crashing App can't fill disk.
- Docker 29 default `log driver` and `cgroupns` fine; `PidsLimit` is `*int64`.
