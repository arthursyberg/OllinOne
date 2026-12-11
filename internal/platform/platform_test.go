package platform

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/moby/moby/client"
)

func TestContainerPassesOverApps(t *testing.T) {
	const app = `{"Id": "app", "Labels": {"com.docker.compose.project": "ollinone", "com.docker.compose.service": "postgres", "ollinone.app": "org.example.notes"}}`
	const real = `{"Id": "real", "Labels": {"com.docker.compose.project": "ollinone", "com.docker.compose.service": "postgres"}}`
	for _, c := range []struct{ name, list, want string }{
		// Docker lists the newest container first.
		{"next to the real one", "[" + app + "," + real + "]", "real"},
		{"while the real one is stopped", "[" + app + "]", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(c.list))
			}))
			defer server.Close()
			cli, err := client.New(client.WithHost("tcp://"+server.Listener.Addr().String()), client.WithAPIVersion("1.48"))
			if err != nil {
				t.Fatal(err)
			}
			defer cli.Close()
			got, err := Container(t.Context(), cli, "ollinone", "postgres")
			if got.ID != c.want || (err == nil) != (c.want != "") {
				t.Fatalf("found %q (%v), want %q", got.ID, err, c.want)
			}
		})
	}
}

func TestAppLabels(t *testing.T) {
	own := map[string]string{"ollinone.instance": "ollinone", "ollinone.app": "org.example.notes"}
	got, changed := AppLabels(nil, "ollinone", "org.example.notes")
	if !changed || !maps.Equal(got, own) {
		t.Errorf("labels for an image with none = %v (changed %v), want %v", got, changed, own)
	}
	if _, changed := AppLabels(got, "ollinone", "org.example.notes"); changed {
		t.Error("labels that are right already count as changed")
	}

	image := map[string]string{
		"com.docker.compose.project": "ollinone", "com.docker.compose.config-hash": "0", "ollinone.platform": "cloudflared",
		"ollinone.app": "org.example.other", "org.opencontainers.image.title": "Notes",
	}
	given := maps.Clone(image)
	got, changed = AppLabels(given, "ollinone", "org.example.notes")
	want := map[string]string{
		"com.docker.compose.project": "", "com.docker.compose.config-hash": "", "ollinone.platform": "",
		"ollinone.instance": "ollinone", "ollinone.app": "org.example.notes", "org.opencontainers.image.title": "Notes",
	}
	if !changed || !maps.Equal(got, want) {
		t.Errorf("labels = %v (changed %v), want %v", got, changed, want)
	}
	if !maps.Equal(given, image) {
		t.Errorf("AppLabels changed the labels it was given: %v", given)
	}
	if _, changed := AppLabels(got, "ollinone", "org.example.notes"); changed {
		t.Error("blanked labels count as changed again")
	}
}
