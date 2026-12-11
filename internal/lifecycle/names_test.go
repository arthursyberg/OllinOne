package lifecycle

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestNamesOfDifferentAppsNeverMeet(t *testing.T) {
	e := &engine{instance: "ollinone"}
	if a, b := e.networkName("org.a-b"), e.networkName("org.a.b"); a == b {
		t.Errorf("org.a-b and org.a.b share the network %s", a)
	}
	for _, c := range []struct{ id1, image1, id2, image2 string }{
		{"org.a-b", "web", "org.a.b", "web"},
		// The end of an id and the start of an image's name must not mix.
		{"org.a", "b-web", "org.a.b", "web"},
		// Ids that only differ past where a name is cut short.
		{"org." + strings.Repeat("a", 80) + ".one", "web", "org." + strings.Repeat("a", 80) + ".two", "web"},
		// Images of one App, too.
		{"org.a", strings.Repeat("b", 62) + "c", "org.a", strings.Repeat("b", 62) + "d"},
	} {
		if a, b := e.containerName(c.id1, c.image1), e.containerName(c.id2, c.image2); a == b {
			t.Errorf("%s of %s and %s of %s share the container name %s", c.image1, c.id1, c.image2, c.id2, a)
		}
	}
	// Hubs sharing a Docker host, whose names are cut short.
	long := strings.Repeat("i", 70)
	if a, b := (&engine{instance: long + "1"}).networkName("org.a"), (&engine{instance: long + "2"}).networkName("org.a"); a == b {
		t.Errorf("two Hubs share the network %s", a)
	}
}

// Caddy looks an App's container up by its name, and a DNS label holds at
// most 63 characters.
func TestContainerNamesAreDNSLabels(t *testing.T) {
	label := regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	for _, c := range []struct{ instance, id, image string }{
		{"ollinone", "org.example.notes", "web"},
		{"ollinone", "org.ends-with-.hyphens-", "web-"},
		{"ollinone", "io.github.some-long-organisation.some-long-app-name", "web"},
		{"ollinone", "org." + strings.Repeat("a", 249), strings.Repeat("b", 63)},
		{strings.Repeat("i", 100), "org.example.notes", "web"},
	} {
		e := &engine{instance: c.instance}
		if n := e.containerName(c.id, c.image); !label.MatchString(n) {
			t.Errorf("container name %s (%d characters) is not a DNS label", n, len(n))
		}
	}
}

// An App installed by an older Hub sits on a network named another way. It
// keeps that network until its containers are made again, so re-addressing
// must work with the network the App is on, not the one it would get now.
func TestReaddressingAnAppOnANetworkWithAnOlderName(t *testing.T) {
	const oldName = "ollinone-app-org-example-notes"
	var connected, disconnected []string
	docker := http.NewServeMux()
	answer := func(v any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	docker.HandleFunc("GET /{version}/containers/json", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("filters"), "com.docker.compose.service=caddy") {
			answer([]map[string]any{{"Id": "caddy"}})(w, r)
			return
		}
		answer([]map[string]any{{"Id": "web"}})(w, r)
	})
	docker.HandleFunc("GET /{version}/containers/caddy/json", answer(map[string]any{
		"Id": "caddy", "NetworkSettings": map[string]any{"Networks": map[string]any{oldName: map[string]any{"Aliases": []string{"old.home.arpa"}}}},
	}))
	docker.HandleFunc("GET /{version}/containers/web/json", answer(map[string]any{
		"Id": "web", "Name": "/" + oldName + "-web", "Config": map[string]any{"Hostname": "web", "Env": []string{"A=1"},
			"Labels": map[string]string{labelInstance: "ollinone", labelApp: "org.example.notes"}}, "HostConfig": map[string]any{},
	}))
	docker.HandleFunc("GET /{version}/networks", answer([]map[string]any{{
		"Id": "net1", "Name": oldName, "Labels": map[string]string{labelInstance: "ollinone", labelApp: "org.example.notes"},
	}}))
	docker.HandleFunc("POST /{version}/networks/{network}/{action}", func(w http.ResponseWriter, r *http.Request) {
		switch n := r.PathValue("network"); {
		case n != oldName && n != "net1":
			http.Error(w, `{"message":"network `+n+` not found"}`, http.StatusNotFound)
		case r.PathValue("action") == "connect":
			connected = append(connected, n)
		default:
			disconnected = append(disconnected, n)
		}
	})
	server := httptest.NewServer(docker)
	defer server.Close()
	t.Setenv("DOCKER_HOST", "tcp://"+server.Listener.Addr().String())
	t.Setenv("DOCKER_API_VERSION", "1.48")
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")

	e, err := newEngine("ollinone")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	recreated, err := e.readdressApp(t.Context(), "org.example.notes", []string{"hub.home.arpa"}, map[string]string{"A": "1"})
	if err != nil {
		t.Fatal(err)
	}
	if recreated || len(connected) != 1 || len(disconnected) != 1 {
		t.Fatalf("recreated = %v, Caddy joined %v and left %v, want it to leave and join the App's network once", recreated, connected, disconnected)
	}
}
