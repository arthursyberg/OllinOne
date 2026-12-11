// Package apppackage defines the App Package manifest and the one checker for
// it, shared by the Hub at install, the Community Source and App Authors.
package apppackage

//go:generate go run ./internal/genlicenses

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ManifestFile is where the manifest lives in an App Package.
const ManifestFile = "ollinone.yaml"

// Package is an App Package's files: the manifest and the icon and
// screenshots it names.
type Package fs.FS

// Problem is one reason an App Package is refused.
type Problem struct {
	// Field is the manifest path the problem is about, such as images[0].image.
	Field   string
	Message string
}

func (p Problem) String() string {
	if p.Field == "" {
		return p.Message
	}
	return p.Field + ": " + p.Message
}

// FormatProblems formats problems one per line.
func FormatProblems(problems []Problem) string {
	var b strings.Builder
	for _, p := range problems {
		b.WriteString(p.String())
		b.WriteByte('\n')
	}
	return b.String()
}

// Check reads the App Package in pkg and applies every check to it. The
// package is accepted only if no problems are returned. The manifest is nil
// when it cannot be read at all.
func Check(pkg Package) (*Manifest, []Problem) {
	raw, err := fs.ReadFile(pkg, ManifestFile)
	if err != nil {
		return nil, []Problem{{Message: fmt.Sprintf("cannot read %s: %v", ManifestFile, err)}}
	}
	m, err := decode(raw)
	if err != nil {
		return nil, []Problem{{Message: fmt.Sprintf("%s is not a valid manifest: %v", ManifestFile, err)}}
	}
	c := &checker{pkg: pkg}
	c.manifest(m)
	return m, c.problems
}

func decode(raw []byte) (*Manifest, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("it is empty")
		}
		return nil, err
	}
	return &m, nil
}

type checker struct {
	pkg      Package
	problems []Problem
}

func (c *checker) add(field, format string, args ...any) {
	c.problems = append(c.problems, Problem{Field: field, Message: fmt.Sprintf(format, args...)})
}

var (
	reverseDomain = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)+$`)
	semver        = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
	lowerName     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	settingKey    = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	dnsLabel      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	digestPinned  = regexp.MustCompile(`^[^@\s]+@sha256:[0-9a-f]{64}$`)
)

// Engines the Hub provisions databases with.
var engines = []string{"postgres", "redis"}

// Longest id and image name. An id is a domain name turned around, and also
// names a folder in every backup, which holds at most 255 characters. An
// image's name is the host name the App's other containers reach it by: one
// DNS label.
const (
	maxID        = 253
	maxImageName = 63
)

// systemVariables are environment variables a setting may not replace.
var systemVariables = []string{"PATH", "HOME", "HOSTNAME", "USER", "PWD", "SHELL", "TERM", "LANG"}

// settingTypes maps each type a Setting may have to whether a default value
// suits it. A secret never has a default.
var settingTypes = map[string]func(any) bool{
	"string":  func(v any) bool { _, ok := v.(string); return ok },
	"number":  func(v any) bool { _, isInt := v.(int); _, isFloat := v.(float64); return isInt || isFloat },
	"boolean": func(v any) bool { _, ok := v.(bool); return ok },
	"secret":  func(any) bool { return false },
}

func (c *checker) manifest(m *Manifest) {
	c.identifier("id", m.ID, "org.example.notes")
	if len(m.ID) > maxID {
		c.add("id", "is %d characters long; it may be at most %d", len(m.ID), maxID)
	}
	c.required("name", m.Name)
	c.required("version", m.Version)
	if m.Version != "" && !semver.MatchString(m.Version) {
		c.add("version", "%q is not a semantic version such as 1.2.0", m.Version)
	}
	c.license(m.License)
	c.required("author", m.Author)
	c.required("description", m.Description)
	c.required("category", m.Category)
	c.file("icon", m.Icon, ".png", ".svg")
	for i, s := range m.Screenshots {
		c.file(fmt.Sprintf("screenshots[%d]", i), s, ".png", ".jpg", ".jpeg", ".webp")
	}
	if m.DataVersion < 1 {
		c.add("dataVersion", "is required and must be a whole number of 1 or more")
	}
	storage := c.needs(m.Needs)
	c.images(m.Images, storage)
	c.databaseNames(m)
	c.web(m.Web)
	c.settings(m.Settings)
	c.oidc(m.OIDC)
	c.path("notices.endpoint", m.Notices.Endpoint)
	if m.SisterApp != nil {
		c.sisterApp(m.SisterApp)
	}
}

func (c *checker) required(field, value string) {
	if strings.TrimSpace(value) == "" {
		c.add(field, "is required")
	}
}

// identifier checks a required lowercase reverse-domain identifier.
func (c *checker) identifier(field, value, example string) {
	c.required(field, value)
	if value != "" && !reverseDomain.MatchString(value) {
		c.add(field, "%q is not a lowercase reverse-domain identifier such as %s", value, example)
	}
}

// path checks a required URL path inside the App, such as /healthz.
func (c *checker) path(field, value string) {
	switch {
	case value == "":
		c.add(field, "is required")
	case !strings.HasPrefix(value, "/"):
		c.add(field, "%q must be a path starting with /", value)
	}
}

// license accepts an SPDX identifier, or an SPDX expression joining several
// with AND, OR, WITH and parentheses, as long as every license named is
// OSI-approved.
func (c *checker) license(expr string) {
	if strings.TrimSpace(expr) == "" {
		c.add("license", "is required, as an SPDX identifier such as MIT")
		return
	}
	tokens := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(expr))
	depth := 0
	wantLicense := true // a license or ( comes next, rather than an operator or )
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch {
		case tok == "(" && wantLicense:
			depth++
		case tok == ")" && !wantLicense && depth > 0:
			depth--
		case (tok == "AND" || tok == "OR") && !wantLicense:
			wantLicense = true
		case tok == "WITH" && !wantLicense && i+1 < len(tokens) && !isOperator(tokens[i+1]):
			i++ // the exception that follows modifies the license before it
		case wantLicense && !isOperator(tok):
			if !osiApproved[tok] {
				c.add("license", "%q is not an OSI-approved SPDX license identifier", tok)
			}
			wantLicense = false
		default:
			c.add("license", "%q is not a well-formed SPDX license expression", expr)
			return
		}
	}
	if wantLicense || depth != 0 {
		c.add("license", "%q is not a well-formed SPDX license expression", expr)
	}
}

func isOperator(tok string) bool {
	switch tok {
	case "AND", "OR", "WITH", "(", ")":
		return true
	}
	return false
}

// file checks that a required file of the package exists with one of exts.
func (c *checker) file(field, p string, exts ...string) {
	if p == "" {
		c.add(field, "is required")
		return
	}
	if !fs.ValidPath(p) {
		c.add(field, "%q must be a path inside the App Package, without leading / or ..", p)
		return
	}
	if !slices.Contains(exts, strings.ToLower(path.Ext(p))) {
		c.add(field, "%q must be one of %s", p, strings.Join(exts, ", "))
	}
	if info, err := fs.Stat(c.pkg, p); err != nil || info.IsDir() {
		c.add(field, "%q is not a file in the App Package", p)
	}
}

// needs checks the App Data the App asks for and returns its storage names.
func (c *checker) needs(n Needs) map[string]bool {
	seen := map[string]bool{}
	for i, db := range n.Databases {
		field := fmt.Sprintf("needs.databases[%d]", i)
		c.name(field+".name", db.Name, seen)
		if !slices.Contains(engines, db.Engine) {
			c.add(field+".engine", "%q is not supported; the Hub provides %s", db.Engine, strings.Join(engines, " and "))
		}
	}
	storage := map[string]bool{}
	for i, s := range n.Storage {
		c.name(fmt.Sprintf("needs.storage[%d].name", i), s.Name, storage)
	}
	secrets := map[string]bool{}
	for i, s := range n.Secrets {
		c.name(fmt.Sprintf("needs.secrets[%d].name", i), s.Name, secrets)
	}
	return storage
}

// name checks a required, unique, lowercase name.
func (c *checker) name(field, value string, seen map[string]bool) {
	switch {
	case value == "":
		c.add(field, "is required")
	case !lowerName.MatchString(value):
		c.add(field, "%q must be lowercase letters, digits and dashes, starting with a letter", value)
	case seen[value]:
		c.add(field, "%q is declared twice", value)
	}
	seen[value] = true
}

func (c *checker) images(images []Image, storage map[string]bool) {
	if len(images) == 0 {
		c.add("images", "at least one image is required")
		return
	}
	names := map[string]bool{}
	webs := 0
	for i, img := range images {
		field := fmt.Sprintf("images[%d]", i)
		c.name(field+".name", img.Name, names)
		if len(img.Name) > maxImageName {
			c.add(field+".name", "is %d characters long; it may be at most %d", len(img.Name), maxImageName)
		}
		if !digestPinned.MatchString(img.Image) {
			c.add(field+".image", "%q must be pinned by digest, as name@sha256:<64 hex digits>", img.Image)
		}
		if img.Web {
			webs++
		}
		if img.Privileged {
			c.add(field+".privileged", "privileged containers are not allowed")
		}
		if img.Network != "" {
			c.add(field+".network", "%s networking is not allowed; the Hub gives each App its own network", img.Network)
		}
		for j, mt := range img.Mounts {
			mf := fmt.Sprintf("%s.mounts[%d]", field, j)
			if mt.HostPath != "" {
				c.add(mf+".hostPath", "host mounts are not allowed; mount a storage area from needs.storage instead")
				continue
			}
			if !storage[mt.Storage] {
				c.add(mf+".storage", "%q is not declared in needs.storage", mt.Storage)
			}
			if !path.IsAbs(mt.Path) {
				c.add(mf+".path", "%q must be an absolute path in the container", mt.Path)
			}
		}
	}
	if webs != 1 {
		c.add("images", "exactly one image must be marked web: true, found %d", webs)
	}
}

// databaseNames refuses an image named like a database server the App asks
// for: the App reaches that server by its engine's name on its own network,
// and half its connections would go to the image's container instead.
func (c *checker) databaseNames(m *Manifest) {
	for i, img := range m.Images {
		if slices.ContainsFunc(m.Needs.Databases, func(d Database) bool { return d.Engine == img.Name }) {
			c.add(fmt.Sprintf("images[%d].name", i), "%q is the name the App reaches its %s databases by", img.Name, img.Name)
		}
	}
}

func (c *checker) web(w Web) {
	switch {
	case w.Address == "":
		c.add("web.address", "is required")
	case !dnsLabel.MatchString(w.Address):
		c.add("web.address", "%q must be one name of lower-case letters, digits and hyphens, at most 63 long, not starting or ending with a hyphen", w.Address)
	case w.Address == "hub":
		// The Tunnel serves the Hub itself at hub.<the Admin's domain>.
		c.add("web.address", "%q is kept for the Hub itself", w.Address)
	}
	if w.Port < 1 || w.Port > 65535 {
		c.add("web.port", "must be a port between 1 and 65535")
	}
	c.path("web.healthCheck", w.HealthCheck)
}

func (c *checker) settings(settings []Setting) {
	keys := map[string]bool{}
	for i, s := range settings {
		field := fmt.Sprintf("settings[%d]", i)
		switch {
		case !settingKey.MatchString(s.Key):
			c.add(field+".key", "%q must be uppercase letters, digits and underscores, starting with a letter", s.Key)
		case strings.HasPrefix(s.Key, "OLLINONE_"):
			c.add(field+".key", "%q must not start with OLLINONE_, which the Hub keeps for its own variables", s.Key)
		case slices.Contains(systemVariables, s.Key):
			c.add(field+".key", "%q is a variable every container needs as it is", s.Key)
		case keys[s.Key]:
			c.add(field+".key", "%q is declared twice", s.Key)
		}
		keys[s.Key] = true
		c.required(field+".label", s.Label)
		suits, known := settingTypes[s.Type]
		if !known {
			c.add(field+".type", "%q must be one of string, number, boolean, secret", s.Type)
			continue
		}
		if s.Default != nil && !suits(s.Default) {
			c.add(field+".default", "%v is not a valid default for a %s", s.Default, s.Type)
		}
	}
}

func (c *checker) oidc(o OIDC) {
	if len(o.RedirectPaths) == 0 {
		c.add("oidc.redirectPaths", "at least one is required; every App signs Users in through the Hub")
	}
	for i, p := range o.RedirectPaths {
		c.path(fmt.Sprintf("oidc.redirectPaths[%d]", i), p)
	}
}

func (c *checker) sisterApp(s *SisterApp) {
	// The Sister App's return address after signing in starts with its id, so
	// the id must be a valid link scheme, as every identifier of this form is.
	c.identifier("sisterApp.id", s.ID, "org.example.notes.mobile")
	if s.Stores.AppStore == "" && s.Stores.PlayStore == "" {
		c.add("sisterApp.stores", "at least one store link is required")
	}
	c.storeLink("sisterApp.stores.appStore", s.Stores.AppStore)
	c.storeLink("sisterApp.stores.playStore", s.Stores.PlayStore)
}

func (c *checker) storeLink(field, link string) {
	if link != "" && !strings.HasPrefix(link, "https://") {
		c.add(field, "%q must be an https:// link", link)
	}
}
