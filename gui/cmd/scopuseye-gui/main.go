// scopuseye-gui: interfaccia grafica di scopuseye.
//
// scopuseye - Guido Cauli
package main

import (
	"flag"
	"fmt"
	"os"

	"fyne.io/fyne/v2/app"

	"github.com/guidocauli/scopuseye/gui/internal/ui"
	"github.com/guidocauli/scopuseye/internal/boot"
	"github.com/guidocauli/scopuseye/internal/version"
)

func main() {
	fs := flag.NewFlagSet("scopuseye-gui", flag.ExitOnError)
	profile := fs.String("profile", "", "profilo di configurazione")
	rem := fs.String("remote", "", "URL del server scopuseye (token in SCOPUSEYE_TOKEN)")
	tok := fs.String("token", "", "token API (meglio la variabile SCOPUSEYE_TOKEN)")
	ver := fs.Bool("version", false, "mostra la versione")
	fs.Parse(os.Args[1:])
	if *ver {
		fmt.Println(version.Banner())
		return
	}
	op, err := boot.Open(*profile, *rem, *tok)
	if err != nil {
		fmt.Fprintln(os.Stderr, "scopuseye-gui:", err)
		os.Exit(1)
	}
	defer op.Close()
	a := ui.New(app.NewWithID("it.guidocauli.scopuseye"), op)
	a.Run()
}
