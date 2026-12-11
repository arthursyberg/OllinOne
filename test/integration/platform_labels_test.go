//go:build integration

package integration

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/moby/moby/client"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// serviceLabels are the labels Compose gives the container of one of the
// platform's services. An App Author can put them on an App's image: on a
// Core the project's name is always ollinone.
func serviceLabels(hub *harness.Hub, service string) map[string]string {
	return map[string]string{
		"com.docker.compose.project":          hub.Project(),
		"com.docker.compose.service":          service,
		"com.docker.compose.container-number": "1",
		"com.docker.compose.oneoff":           "False",
		// Compose passes over containers without this one.
		"com.docker.compose.config-hash": strings.Repeat("0", 64),
	}
}

// wantOnlyPlatformInCompose checks that Compose takes no App's container
// for one of the platform's.
func wantOnlyPlatformInCompose(t *testing.T, hub *harness.Hub) {
	t.Helper()
	for _, name := range strings.Fields(hub.Compose(t, "ps", "--all", "--format", "{{.Name}}")) {
		if strings.HasPrefix(name, hub.Project()+"-app-") {
			t.Errorf("Compose takes the App's container %s for the platform's", name)
		}
	}
}

// Docker copies an image's labels onto its containers, so an App's image
// can carry those the Hub and Compose find the platform's containers by.
func TestAppsWhoseImagesPoseAsThePlatformAreNotTakenForIt(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t)
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)

	apps := []harness.FixtureApp{{Name: "notes", Variant: harness.FixtureOK}}
	// One for each service, and one for a service the platform lacks,
	// whose containers Compose removes as orphans.
	var posers []string
	for _, service := range []string{"caddy", "postgres", "valkey", "hub", "gone"} {
		id := "org.ollinone.fixture.as-" + service
		posers = append(posers, id)
		apps = append(apps, harness.FixtureApp{
			Name: "notes", Variant: harness.FixtureOK, Labels: serviceLabels(hub, service),
			Edit: func(m string) string {
				m = strings.Replace(m, "id: "+notesID, "id: "+id, 1)
				return strings.Replace(m, "address: notes", "address: as-"+service, 1)
			},
		})
	}
	harness.PublishToSource(t, source, apps...)
	refreshShop(t, admin)
	for _, id := range posers {
		installNotes(t, admin, id)
	}

	// The Hub still joins the real Caddy and database servers to another
	// App's network, and backs up and restores through the real ones.
	installNotes(t, admin, notesID)
	c := hub.Client(t)
	writeNotesData(t, c, notesURL)
	before := readNotesData(t, c, notesURL)
	b := takeBackup(t, admin)
	changeNotesData(t, c, notesURL)
	if r := restoreApp(admin, b.ID, notesID); r.StatusCode != http.StatusNoContent {
		t.Fatalf("restoring the notes App: %s %s", r.Status, r.Body)
	}
	if after := readNotesData(t, c, notesURL); !sameData(after, before) {
		t.Fatalf("after the restore the App finds %+v, want %+v", after, before)
	}

	// A Core starts and updates the platform this way. It must leave the
	// Apps alone.
	wantOnlyPlatformInCompose(t, hub)
	hub.Compose(t, "up", "--detach", "--wait", "--no-build", "--remove-orphans")
	hub.WaitReady(t)
	for _, id := range append(posers, notesID) {
		wantAppState(t, admin, id, "running", "healthy")
	}
}

// Hubs before this was fixed made containers that kept their image's
// labels. A Hub that starts on such a Core puts them right.
func TestAnAppThatAlreadyPosesAsThePlatformIsPutRightWhenTheHubStarts(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	installNotes(t, admin, notesID)
	c := hub.Client(t)
	writeNotesData(t, c, notesURL)
	before := readNotesData(t, c, notesURL)

	addLabels(t, hub, notesID, serviceLabels(hub, "postgres"))
	hub.Restart(t, "hub")

	wantAppState(t, admin, notesID, "running", "healthy")
	if after := readNotesData(t, c, notesURL); !sameData(after, before) {
		t.Fatalf("after the Hub started the App finds %+v, want %+v", after, before)
	}
	wantOnlyPlatformInCompose(t, hub)
	takeBackup(t, admin)
}

// addLabels makes the App's container again with labels added, as a Hub
// that let its image's labels through would have made it.
func addLabels(t *testing.T, hub *harness.Hub, appID string, labels map[string]string) {
	t.Helper()
	cli, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	ctx := t.Context()
	list, err := cli.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).
		Add("label", "ollinone.instance="+hub.Project()).Add("label", "ollinone.app="+appID)})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("the App's containers: %+v (%v), want one", list.Items, err)
	}
	in, err := cli.ContainerInspect(ctx, list.Items[0].ID, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	old := in.Container
	maps.Copy(old.Config.Labels, labels)
	if _, err := cli.ContainerRemove(ctx, old.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	made, err := cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: strings.TrimPrefix(old.Name, "/"), Config: old.Config, HostConfig: old.HostConfig,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.ContainerStart(ctx, made.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
}
