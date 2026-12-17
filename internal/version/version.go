// Package version espone nome, versione e credits di scopuseye.
package version

const (
	Name    = "scopuseye"
	Version = "0.5.0-dev"
	// Credits: nome dell'autore. L'indirizzo email va aggiunto qui, in un
	// unico punto, e viene riusato da intestazioni e output di versione.
	Credits = "Guido Cauli"
)

// Banner restituisce la riga di intestazione con i credits.
func Banner() string { return Name + " " + Credits + " v" + Version }

// UserAgent è l'identificativo inviato nelle richieste HTTP.
func UserAgent() string { return Name + "/" + Version }
