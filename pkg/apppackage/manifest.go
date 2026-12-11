package apppackage

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Manifest is the App Package's declaration of what its App needs from the
// Core. App Authors write it as ollinone.yaml at the root of the package.
type Manifest struct {
	// ID identifies the App across versions and Sources, in reverse-domain
	// form (org.example.notes). App Data follows it.
	ID          string   `yaml:"id"`
	Name        string   `yaml:"name"`
	Version     string   `yaml:"version"`
	License     string   `yaml:"license"`
	Author      string   `yaml:"author"`
	Description string   `yaml:"description"`
	Icon        string   `yaml:"icon"`
	Screenshots []string `yaml:"screenshots"`
	Category    string   `yaml:"category"`
	// Changes says what changed in this version, for the Admin deciding
	// whether to update to it. Optional.
	Changes string `yaml:"changes"`

	// DataVersion numbers the shape of the App's App Data. It never decreases
	// from one version of the App to the next, so the Hub can refuse to run an
	// older version on App Data written by a newer one.
	DataVersion DataVersion `yaml:"dataVersion"`

	Images    []Image    `yaml:"images"`
	Web       Web        `yaml:"web"`
	Needs     Needs      `yaml:"needs"`
	Settings  []Setting  `yaml:"settings"`
	OIDC      OIDC       `yaml:"oidc"`
	Notices   Notices    `yaml:"notices"`
	SisterApp *SisterApp `yaml:"sisterApp"`
}

// Image is one container of the App, pinned by digest.
type Image struct {
	Name  string `yaml:"name"`
	Image string `yaml:"image"`
	// Web marks the one image the Hub routes the App's address to.
	Web    bool    `yaml:"web"`
	Mounts []Mount `yaml:"mounts"`

	// The fields below exist only so the checker can name what it refuses.
	Privileged bool   `yaml:"privileged"`
	Network    string `yaml:"network"`
}

// Mount places one of the App's storage areas inside a container.
type Mount struct {
	Storage string `yaml:"storage"`
	Path    string `yaml:"path"`
	// HostPath is always refused: Apps never see the Core's file system.
	HostPath string `yaml:"hostPath"`
}

// Web says where the Hub sends the App's traffic and how it knows the App is up.
type Web struct {
	// Address is the name the App asks to be served at: notes is served
	// at notes.<the Hub's domain>. One DNS label.
	Address     string `yaml:"address"`
	Port        int    `yaml:"port"`
	HealthCheck string `yaml:"healthCheck"`
}

// Needs lists the App Data the Hub provisions for the App.
type Needs struct {
	Databases []Database `yaml:"databases"`
	Storage   []Storage  `yaml:"storage"`
	Secrets   []Secret   `yaml:"secrets"`
}

// Database is one database the Hub creates for the App.
type Database struct {
	Name   string `yaml:"name"`
	Engine string `yaml:"engine"`
}

// Storage is one named file-storage area the Hub creates for the App.
type Storage struct {
	Name string `yaml:"name"`
}

// Secret is one random key the Hub generates for the App, such as a key
// for signing its own cookies. It is App Data: installing the App again
// finds the same value.
type Secret struct {
	Name string `yaml:"name"`
}

// Setting is a field the Admin fills in when installing the App.
type Setting struct {
	Key      string `yaml:"key"`
	Label    string `yaml:"label"`
	Type     string `yaml:"type"`
	Default  any    `yaml:"default"`
	Required bool   `yaml:"required"`
}

// OIDC lists where the Hub may send Users back after they sign in. The Hub
// supplies the issuer, client id and client secret.
type OIDC struct {
	RedirectPaths []string `yaml:"redirectPaths"`
}

// Notices names the endpoint where the App receives Core notices, such as
// User Deletion.
type Notices struct {
	Endpoint string `yaml:"endpoint"`
}

// SisterApp declares the App's phone app, connected by Pairing.
type SisterApp struct {
	// ID is a lowercase reverse-domain identifier, and the link scheme the
	// Hub sends the User back to after they sign in: <id>:/signed-in.
	ID     string `yaml:"id" json:"id"`
	Stores Stores `yaml:"stores" json:"stores"`
}

// Stores links to the Sister App in the phone app stores.
type Stores struct {
	AppStore  string `yaml:"appStore" json:"appStore,omitempty"`
	PlayStore string `yaml:"playStore" json:"playStore,omitempty"`
}

// DataVersion numbers the shape of an App's App Data: a whole number of 1 or
// more that never decreases from one version of the App to the next.
type DataVersion int

// UnmarshalYAML accepts only whole numbers, where YAML would otherwise
// truncate 2.5 to 2.
func (v *DataVersion) UnmarshalYAML(node *yaml.Node) error {
	var n int
	if node.Tag != "!!int" || node.Decode(&n) != nil {
		return fmt.Errorf("line %d: dataVersion %q is not a whole number", node.Line, node.Value)
	}
	*v = DataVersion(n)
	return nil
}
