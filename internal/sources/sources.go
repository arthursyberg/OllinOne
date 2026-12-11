// Package sources reads the Sources the Shop draws from. A Source is a Git
// repository of App Packages, one per folder under apps/:
//
//	apps/<any folder name>/ollinone.yaml (plus the icon and screenshots it names)
//
// The Hub clones each Source into a local cache and lists every App Package
// it finds. Packages are listed as they are; the checker runs at install.
package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

// Sources on the Core's own disk are read in process: the Hub image has
// no git binary for go-git's default file transport to run.
func init() {
	client.InstallProtocol("file", server.DefaultServer)
}

// Name names a Source.
type Name string

// The two Sources there are. When an App is in both, the Official one is
// listed.
const (
	Official  Name = "official"
	Community Name = "community"
)

// The fixed addresses OllinOne publishes its Sources at. A Hub reads these
// unless its configuration names others, as tests do.
const (
	OfficialURL  = "https://github.com/arthursyberg/ollinone-official-source.git"
	CommunityURL = "https://github.com/arthursyberg/ollinone-community-source.git"
)

// Source says where to fetch one Source from.
type Source struct {
	Name Name
	// URL is the Git repository's address: an https:// URL, or a path or
	// file:// URL to a repository on the Core.
	URL string
}

// Listing is one App Package as the Shop shows it.
type Listing struct {
	Source   Name
	Manifest *apppackage.Manifest
	// pkg is the App Package's files, for the checker; dir is the folder
	// they are in.
	pkg apppackage.Package
	dir string
}

// Unreviewed says the OllinOne team has not reviewed the App by hand: it
// comes from the Community Source.
func (l Listing) Unreviewed() bool { return l.Source != Official }

// ErrNotListed means no Source lists the App.
var ErrNotListed = errors.New("sources: no Source lists this App")

// ErrNoSuchFile means the App Package names no such icon or screenshot.
var ErrNoSuchFile = errors.New("sources: the App Package names no such file")

// Shop is the Shop's view of the Sources: the App Packages they list.
type Shop struct {
	sources  []Source
	cacheDir string
	log      *slog.Logger

	mu      sync.Mutex
	loaded  bool
	entries []Listing
	// all holds every Source's listings, an App in both Sources twice.
	all []Listing
	// dirs is the current clone of each Source.
	dirs map[Name]string
}

// New returns a Shop of sources, cached under cacheDir. Official Sources
// should come first.
func New(srcs []Source, cacheDir string, log *slog.Logger) *Shop {
	return &Shop{sources: srcs, cacheDir: cacheDir, log: log, dirs: map[Name]string{}}
}

// Refresh fetches every Source again and replaces the listings. A Source
// that cannot be fetched keeps its previous listings and makes Refresh
// return an error.
func (c *Shop) Refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refreshLocked(ctx)
}

func (c *Shop) refreshLocked(ctx context.Context) error {
	if !c.loaded {
		// Clones left by an earlier run of the Hub.
		_ = os.RemoveAll(c.cacheDir)
	}
	if err := os.MkdirAll(c.cacheDir, 0o700); err != nil {
		return fmt.Errorf("sources: %w", err)
	}
	var (
		entries []Listing
		errs    []error
	)
	for _, src := range c.sources {
		dir, err := os.MkdirTemp(c.cacheDir, string(src.Name)+"-")
		if err == nil {
			err = clone(ctx, src.URL, dir)
		}
		if err != nil {
			os.RemoveAll(dir)
			errs = append(errs, fmt.Errorf("sources: fetching the %s Source: %w", src.Name, err))
			for _, e := range c.all {
				if e.Source == src.Name {
					entries = append(entries, e)
				}
			}
			continue
		}
		if old, ok := c.dirs[src.Name]; ok {
			os.RemoveAll(old)
		}
		c.dirs[src.Name] = dir
		entries = append(entries, read(src.Name, dir, c.log)...)
	}
	c.all = entries
	c.entries = dedupe(entries)
	c.loaded = true
	return errors.Join(errs...)
}

// List returns every App the Sources list, fetching them first if they
// have never been fetched.
func (c *Shop) List(ctx context.Context) ([]Listing, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		if err := c.refreshLocked(ctx); err != nil && len(c.entries) == 0 {
			return nil, err
		}
	}
	return append([]Listing(nil), c.entries...), nil
}

// Get returns the listing of the App with the given id.
func (c *Shop) Get(ctx context.Context, appID string) (Listing, error) {
	listings, err := c.List(ctx)
	if err != nil {
		return Listing{}, err
	}
	for _, l := range listings {
		if l.Manifest.ID == appID {
			return l, nil
		}
	}
	return Listing{}, ErrNotListed
}

// File returns the icon or a screenshot of the listed App with the given
// id, by the path its manifest names it with. No other file of a package
// is served, and none outside it: a symbolic link that leads out of the
// package is refused.
func (c *Shop) File(ctx context.Context, appID, name string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, l := range c.entries {
		if l.Manifest.ID != appID {
			continue
		}
		if name == "" || (name != l.Manifest.Icon && !slices.Contains(l.Manifest.Screenshots, name)) {
			return nil, ErrNoSuchFile
		}
		root, err := os.OpenRoot(l.dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		f, err := root.Open(name)
		if err != nil {
			return nil, ErrNoSuchFile
		}
		defer f.Close()
		if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
			return nil, ErrNoSuchFile
		}
		return io.ReadAll(io.LimitReader(f, maxFile))
	}
	return nil, ErrNotListed
}

// maxFile caps the size of an icon or screenshot the Hub serves.
const maxFile = 10 << 20

// Run refreshes the Sources every interval until ctx ends, starting at
// once, and calls after (if set) after each refresh, whether or not every
// Source could be fetched.
func (c *Shop) Run(ctx context.Context, interval time.Duration, after func(context.Context)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := c.Refresh(ctx); err != nil && c.log != nil && ctx.Err() == nil {
			c.log.Warn("fetching Sources", "err", err)
		}
		if after != nil && ctx.Err() == nil {
			after(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Query narrows the Shop to the Apps an Admin is looking for. Empty
// fields match everything.
type Query struct {
	// Text matches an App whose name contains it, ignoring case.
	Text     string
	Category string
	Source   Name
}

// Filter returns the listings that match q, in their order.
func Filter(listings []Listing, q Query) []Listing {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	var out []Listing
	for _, l := range listings {
		m := l.Manifest
		if text != "" && !strings.Contains(strings.ToLower(m.Name), text) {
			continue
		}
		if q.Category != "" && !strings.EqualFold(strings.TrimSpace(m.Category), strings.TrimSpace(q.Category)) {
			continue
		}
		if q.Source != "" && l.Source != q.Source {
			continue
		}
		out = append(out, l)
	}
	return out
}

// Categories returns the categories the listings use, sorted, each once
// however App Authors capitalised it (Filter ignores case too). With none
// it returns an empty list, not nil, which the API would send as null.
func Categories(listings []Listing) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, l := range listings {
		c := strings.ToLower(strings.TrimSpace(l.Manifest.Category))
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// Check returns the listing of the App with the given id and what the
// checker finds wrong with its package. It holds the Shop while it reads
// the package, so a refresh cannot remove the files from under it.
func (c *Shop) Check(ctx context.Context, appID string) (Listing, []apppackage.Problem, error) {
	return c.check(ctx, appID, "")
}

// CheckIn is Check for the App's listing in one Source only, whether or
// not the other Source lists it too: an App installed from a Source is
// offered only the versions that Source lists.
func (c *Shop) CheckIn(ctx context.Context, appID string, source Name) (Listing, []apppackage.Problem, error) {
	return c.check(ctx, appID, source)
}

func (c *Shop) check(ctx context.Context, appID string, source Name) (Listing, []apppackage.Problem, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		if err := c.refreshLocked(ctx); err != nil && len(c.entries) == 0 {
			return Listing{}, nil, err
		}
	}
	entries := c.entries
	if source != "" {
		entries = c.all
	}
	for _, l := range entries {
		if l.Manifest.ID == appID && (source == "" || l.Source == source) {
			m, problems := apppackage.Check(l.pkg)
			if m != nil {
				l.Manifest = m
			}
			return l, problems, nil
		}
	}
	return Listing{}, nil, ErrNotListed
}

// clone fetches the latest commit of url's default branch into dir.
func clone(ctx context.Context, url, dir string) error {
	branch, err := defaultBranch(ctx, url)
	if err != nil {
		return err
	}
	opts := &git.CloneOptions{URL: url, ReferenceName: branch, SingleBranch: true, Depth: 1}
	if ep, err := transport.NewEndpoint(url); err == nil && ep.Protocol == "file" {
		// The in-process file server cannot make shallow clones.
		opts.Depth = 0
	}
	_, err = git.PlainCloneContext(ctx, dir, false, opts)
	return err
}

// defaultBranch is the branch url's HEAD points to. go-git's in-process
// file server does not advertise HEAD, so a repository without one falls
// back to main, then master, then its only branch. That server also only
// opens bare repositories (or the .git folder of one with a work tree).
func defaultBranch(ctx context.Context, url string) (plumbing.ReferenceName, error) {
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "origin", URLs: []string{url}})
	refs, err := remote.ListContext(ctx, &git.ListOptions{})
	if err != nil {
		return "", err
	}
	branches := map[plumbing.ReferenceName]bool{}
	for _, r := range refs {
		if r.Name() == plumbing.HEAD && r.Type() == plumbing.SymbolicReference {
			return r.Target(), nil
		}
		if r.Name().IsBranch() {
			branches[r.Name()] = true
		}
	}
	for _, b := range []plumbing.ReferenceName{plumbing.Main, plumbing.Master} {
		if branches[b] {
			return b, nil
		}
	}
	if len(branches) == 1 {
		for b := range branches {
			return b, nil
		}
	}
	return "", errors.New("the repository has no default branch")
}

// read lists the App Packages in a cloned Source. A package whose manifest
// cannot be read at all is skipped and logged; one that reads but fails
// other checks is still listed, and refused at install.
func read(name Name, repo string, log *slog.Logger) []Listing {
	appsDir := filepath.Join(repo, "apps")
	ents, err := os.ReadDir(appsDir)
	if err != nil {
		if log != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Warn("reading Source", "source", name, "err", err)
		}
		return nil
	}
	var out []Listing
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(appsDir, e.Name())
		pkg := os.DirFS(dir)
		m, problems := apppackage.Check(pkg)
		if m == nil || m.ID == "" {
			if log != nil {
				log.Warn("skipping unreadable App Package", "source", name, "folder", e.Name(), "problems", apppackage.FormatProblems(problems))
			}
			continue
		}
		out = append(out, Listing{Source: name, Manifest: m, pkg: pkg, dir: dir})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.Name < out[j].Manifest.Name })
	return out
}

// dedupe keeps the first listing of each App id: Official Sources come
// first, so an App in both is listed once, as Official.
func dedupe(entries []Listing) []Listing {
	seen := map[string]bool{}
	var out []Listing
	for _, e := range entries {
		if seen[e.Manifest.ID] {
			continue
		}
		seen[e.Manifest.ID] = true
		out = append(out, e)
	}
	return out
}
