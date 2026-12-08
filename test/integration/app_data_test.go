//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

func installWith(c *harness.Client, appID string, settings map[string]any) *harness.Response {
	return c.WithTimeout(5*time.Minute).Post("/api/v1/apps", map[string]any{"appId": appID, "settings": settings})
}

// appEnv reads one of the App's environment variables through its route.
func appEnv(t *testing.T, c *harness.Client, appURL, key string) (string, bool) {
	t.Helper()
	var v struct {
		Value string
		Set   bool
	}
	c.DoURL(http.MethodGet, appURL+"/env?key="+key, nil).JSON(t, &v)
	return v.Value, v.Set
}

func TestAnAppGetsItsSettingsSecretsRedisAndFiles(t *testing.T) {
	t.Parallel()
	source := harness.FixtureSource(t, harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)

	// The install screen learns the settings to ask for from the Shop.
	r := admin.Get("/api/v1/shop")
	var listing struct {
		Apps []struct {
			Settings []struct {
				Key, Label, Type string
				Default          any
				Required         bool
			}
		}
	}
	r.JSON(t, &listing)
	if s := listing.Apps[0].Settings; len(s) != 4 || s[0].Key != "GREETING" || s[0].Default != "hello" || s[3].Type != "secret" {
		t.Fatalf("settings offered by the Shop = %+v", s)
	}

	// Settings that do not suit the App are refused before anything is made.
	if r := installWith(admin, notesID, map[string]any{"NOTE_LIMIT": "many"}); r.StatusCode != http.StatusUnprocessableEntity || errorCode(t, r) != "invalid_settings" {
		t.Fatalf("installing with a word for a number: %s %s", r.Status, r.Body)
	}

	const token = "tok-7f3a9c0e2b"
	if r := installWith(admin, notesID, map[string]any{"GREETING": "hola", "NOTE_LIMIT": 7, "API_TOKEN": token}); r.StatusCode != http.StatusCreated {
		t.Fatalf("install: %s %s", r.Status, r.Body)
	}
	c := hub.Client(t)
	notes := "https://notes." + harness.DefaultHost

	// Settings arrive as filled in, or as their defaults.
	for key, want := range map[string]string{"GREETING": "hola", "NOTE_LIMIT": "7", "SHOW_DRAFTS": "false", "API_TOKEN": token} {
		if got, _ := appEnv(t, c, notes, key); got != want {
			t.Errorf("setting %s = %q, want %q", key, got, want)
		}
	}
	// The secret it asked for is generated for it.
	cookieKey, _ := appEnv(t, c, notes, "OLLINONE_SECRET_COOKIE_KEY")
	if len(cookieKey) != 64 {
		t.Errorf("generated secret = %q, want 64 hexadecimal digits", cookieKey)
	}

	// Its Redis database works, and is its own.
	if r := c.DoURL(http.MethodPut, notes+"/redis?key=k&value=v1", nil); r.StatusCode != http.StatusNoContent {
		t.Fatalf("writing to Redis: %s %s", r.Status, r.Body)
	}
	var got struct{ Value string }
	c.DoURL(http.MethodGet, notes+"/redis?key=k", nil).JSON(t, &got)
	if got.Value != "v1" {
		t.Fatalf("read back %q from Redis", got.Value)
	}
	own, _ := appEnv(t, c, notes, "OLLINONE_REDIS_CACHE_DATABASE")
	ownDB, err := strconv.Atoi(own)
	if err != nil || ownDB < 1 {
		t.Fatalf("the App's Redis database is %q", own)
	}
	for _, db := range []int{0, ownDB + 1} {
		var sel struct {
			OK    bool
			Error string
		}
		c.DoURL(http.MethodGet, notes+"/redis/select?db="+strconv.Itoa(db), nil).JSON(t, &sel)
		if sel.OK {
			t.Errorf("the App's Redis user may switch to database %d", db)
		}
	}

	// Commands that reach past its own database are refused; scripts
	// within it work.
	may := func(args ...string) bool {
		q := url.Values{"arg": args}
		var res struct{ OK bool }
		c.DoURL(http.MethodGet, notes+"/redis/cmd?"+q.Encode(), nil).JSON(t, &res)
		return res.OK
	}
	for _, cmd := range [][]string{{"FLUSHALL"}, {"KEYS", "*"}, {"SWAPDB", "0", "1"}, {"FUNCTION", "FLUSH"},
		{"FCALL", "f", "0"}, {"SCRIPT", "FLUSH"}, {"CONFIG", "GET", "*"}, {"PUBLISH", "news", "hi"}} {
		if may(cmd...) {
			t.Errorf("the App's Redis user may run %v", cmd)
		}
	}
	if !may("EVAL", "return redis.call('get', KEYS[1])", "1", "k") {
		t.Error("the App's Redis user may not run a script on its own keys")
	}

	// Its storage area is mounted where its package says, and writable.
	if r := c.DoURL(http.MethodPut, notes+"/files?name=a.txt", "kept"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("writing a file: %s %s", r.Status, r.Body)
	}
	if r := c.DoURL(http.MethodGet, notes+"/files?name=a.txt", nil); !strings.Contains(string(r.Body), "kept") {
		t.Fatalf("reading the file back: %s %s", r.Status, r.Body)
	}

	// An Admin with a dump of the Hub's database, as a copy of the disk
	// or a backup would hold, finds no secret in it in the clear.
	redisPassword, _ := appEnv(t, c, notes, "OLLINONE_REDIS_CACHE_PASSWORD")
	pgPassword, _ := appEnv(t, c, notes, "OLLINONE_POSTGRES_MAIN_PASSWORD")
	dump := hub.Compose(t, "exec", "-T", "--env", "PGPASSWORD=hub", "postgres", "pg_dump", "--username", "hub", "--data-only", "hub")
	if !strings.Contains(dump, "GREETING") {
		t.Fatal("the dump does not hold the App's settings: the check below would prove nothing")
	}
	for name, secret := range map[string]string{"Redis password": redisPassword, "PostgreSQL password": pgPassword,
		"generated secret": cookieKey, "secret setting": token} {
		if secret == "" || strings.Contains(dump, secret) {
			t.Errorf("the %s %q is in the Hub's database in the clear", name, secret)
		}
	}

	// A Valkey restart keeps the App's user and data.
	hub.Restart(t, "valkey")
	deadline := time.Now().Add(30 * time.Second)
	for {
		got.Value = ""
		r := c.DoURL(http.MethodGet, notes+"/redis?key=k", nil)
		if r.StatusCode == http.StatusOK {
			r.JSON(t, &got)
		}
		if got.Value == "v1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after Valkey restarted the App reads %s %s", r.Status, r.Body)
		}
		time.Sleep(time.Second)
	}
}

func TestAppsCannotReachEachOthersRedisDatabases(t *testing.T) {
	t.Parallel()
	other := func(m string) string {
		m = strings.Replace(m, "id: "+notesID, "id: org.ollinone.fixture.other", 1)
		return strings.Replace(m, "address: notes", "address: other", 1)
	}
	source := harness.FixtureSource(t,
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK},
		harness.FixtureApp{Name: "notes", Variant: harness.FixtureOK, Edit: other})
	hub := harness.Start(t, harness.WithOfficialSource(source))
	admin := signedInAdmin(t, hub)
	for _, id := range []string{notesID, "org.ollinone.fixture.other"} {
		if r := install(admin, id); r.StatusCode != http.StatusCreated {
			t.Fatalf("install %s: %s %s", id, r.Status, r.Body)
		}
	}
	c := hub.Client(t)
	notes, otherURL := "https://notes."+harness.DefaultHost, "https://other."+harness.DefaultHost

	mine, _ := appEnv(t, c, notes, "OLLINONE_REDIS_CACHE_DATABASE")
	theirs, _ := appEnv(t, c, otherURL, "OLLINONE_REDIS_CACHE_DATABASE")
	if mine == theirs {
		t.Fatalf("both Apps were given Redis database %s", mine)
	}
	var sel struct{ OK bool }
	c.DoURL(http.MethodGet, notes+"/redis/select?db="+url.QueryEscape(theirs), nil).JSON(t, &sel)
	if sel.OK {
		t.Error("an App may switch to another App's Redis database")
	}
	// Each App's secrets are its own.
	a, _ := appEnv(t, c, notes, "OLLINONE_SECRET_COOKIE_KEY")
	b, _ := appEnv(t, c, otherURL, "OLLINONE_SECRET_COOKIE_KEY")
	if a == b {
		t.Error("two Apps were given the same secret")
	}
	// And so are their files.
	c.DoURL(http.MethodPut, notes+"/files?name=private.txt", "mine")
	if r := c.DoURL(http.MethodGet, otherURL+"/files?name=private.txt", nil); r.StatusCode == http.StatusOK {
		t.Error("another App can read an App's file")
	}
}
