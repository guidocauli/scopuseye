// mockscopus: server Scopus finto per provare scopuseye senza API key.
//
//	mockscopus -n 500 -addr 127.0.0.1:8099
//	SCOPUSEYE_BASEURL=http://127.0.0.1:8099 SCOPUSEYE_APIKEY=x scopuseye search 'TITLE(x)'
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"

	"github.com/guidocauli/scopuseye/internal/mockscopus"
)

func main() {
	n := flag.Int("n", 500, "numero di documenti")
	addr := flag.String("addr", "127.0.0.1:8099", "indirizzo di ascolto")
	searchQ := flag.Int("search-quota", 0, "quota Search per sessione (0 = illimitata)")
	absQ := flag.Int("abstract-quota", 0, "quota Abstract per sessione (0 = illimitata)")
	flag.Parse()
	m := mockscopus.New(*n)
	m.SearchLimit, m.AbsLimit = *searchQ, *absQ
	m.Close()  // il server di test non serve: riuso solo il gestore
	m.URL = "" // i link assoluti usano l'host della richiesta
	fmt.Println("mockscopus in ascolto su", *addr)
	log.Fatal(http.ListenAndServe(*addr, m))
}
