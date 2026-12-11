// Package platform tells the platform's own containers (Caddy, PostgreSQL,
// Valkey and the Hub, which Compose runs) from Apps' containers.
//
// Docker copies the labels of an image onto its containers, and an App
// Author writes an App's image. So a label only says what a container is
// when the Hub set it: every container the Hub makes for an App carries
// LabelApp, set by the Hub over whatever the image says.
package platform

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Labels on every Docker object the Hub creates for an App.
const (
	LabelInstance = "ollinone.instance"
	LabelApp      = "ollinone.app"
)

// The labels Compose finds its containers by.
const (
	composeLabels       = "com.docker.compose."
	composeProjectLabel = composeLabels + "project"
	composeServiceLabel = composeLabels + "service"
)

// Container finds the running container of a Compose service of the
// platform named instance. It never returns an App's container, even one
// whose image carries the service's labels.
func Container(ctx context.Context, cli *client.Client, instance, service string) (container.Summary, error) {
	res, err := cli.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).
		Add("label", composeProjectLabel+"="+instance).
		Add("label", composeServiceLabel+"="+service)})
	if err != nil {
		return container.Summary{}, err
	}
	for _, c := range res.Items {
		if _, app := c.Labels[LabelApp]; !app {
			return c, nil
		}
	}
	return container.Summary{}, fmt.Errorf("the platform's %s container is not running", service)
}

// AppLabels returns the labels for a container of the App, given those it
// has or would take from its image, and whether they differ from given.
// The labels Compose and OllinOne go by are blanked, since a container
// cannot drop a label its image has: Compose, which the Core runs the
// platform with, would otherwise take the App's container for its own.
func AppLabels(given map[string]string, instance, appID string) (map[string]string, bool) {
	out := maps.Clone(given)
	if out == nil {
		out = map[string]string{}
	}
	for k := range out {
		if strings.HasPrefix(k, composeLabels) || strings.HasPrefix(k, "ollinone.") {
			out[k] = ""
		}
	}
	out[LabelInstance], out[LabelApp] = instance, appID
	return out, !maps.Equal(out, given)
}
