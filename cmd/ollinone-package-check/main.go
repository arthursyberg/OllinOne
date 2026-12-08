// Command ollinone-package-check runs the same App Package checks as the Hub
// and the Community Source, so App Authors can find problems before they
// publish.
//
// Usage:
//
//	ollinone-package-check [-previous DIR] DIR
//
// DIR is an App Package: a folder holding ollinone.yaml and the icon and
// screenshots it names. With -previous, the package is also checked as an
// update of the earlier version in that folder: same App, and a data version
// that has not decreased. It exits 0 when every check passes, 1 when a check
// fails, and 2 on a usage error or when the previous version does not
// pass its own checks.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/arthursyberg/OllinOne/pkg/apppackage"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("ollinone-package-check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	previous := flags.String("previous", "", "folder of the App's previous version, to check the update against")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: ollinone-package-check [-previous DIR] DIR")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	dir := flags.Arg(0)

	m, problems := apppackage.Check(os.DirFS(dir))
	if m != nil && *previous != "" {
		prev, prevProblems := apppackage.Check(os.DirFS(*previous))
		if prev == nil || len(prevProblems) != 0 {
			fmt.Fprintf(stderr, "the previous version in %s does not pass its own checks:\n%s", *previous, apppackage.FormatProblems(prevProblems))
			return 2
		}
		problems = append(problems, apppackage.CheckUpgrade(prev, m)...)
	}
	if len(problems) != 0 {
		fmt.Fprintf(stdout, "%s fails %d check(s):\n%s", dir, len(problems), apppackage.FormatProblems(problems))
		return 1
	}
	fmt.Fprintf(stdout, "%s %s passes every check\n", m.ID, m.Version)
	return 0
}
