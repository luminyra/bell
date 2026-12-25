// Command bell is the notification service of the Luminyra platform.
//
//	bell -config bell.toml        serve
//	bell check -config bell.toml  validate the configuration and exit
//	bell user delete APP [ID...] [-yes] [-config bell.toml]
//	                              find the users whom ward deleted without bell
//	                              hearing of it, and with -yes delete what bell
//	                              keeps of them
//	bell import OLD.toml [-yes] [-templates DIR] [-config bell.toml]
//	                              move the apps, channels and templates of a
//	                              configuration file from before they were in the
//	                              database into it, once
//	bell keygen                   print a new key for [secrets]
//	bell version                  print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	_ "time/tzdata" // quiet hours in any time zone, in images without zoneinfo

	"github.com/luminyra/bell/internal/bell"
	"github.com/luminyra/srv"
)

func main() {
	srv.Main(func(ctx context.Context) error { return run(ctx, os.Args[1:], os.Stdout, nil) })
}

func run(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "check":
		return check(args[1:], stdout, lookup)
	case "user":
		if len(args) < 2 || args[1] != "delete" {
			return srv.UsageError(errors.New("usage: bell user delete APP [ID...] [-yes] [-config bell.toml]"))
		}
		return bell.DeleteUsers(ctx, args[2:], bell.Options{Version: srv.Version(), Lookup: lookup}, stdout)
	case "import":
		return bell.Import(ctx, args[1:], bell.Options{Version: srv.Version(), Lookup: lookup}, stdout)
	case "keygen":
		return bell.Keygen(stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, srv.Version())
		return err
	}
	return bell.Run(ctx, args, bell.Options{Version: srv.Version(), Lookup: lookup})
}

func check(args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	if _, err := bell.Load(args, lookup, stdout); err != nil {
		return err
	}
	_, err := fmt.Fprintln(stdout, "configuration ok")
	return err
}
