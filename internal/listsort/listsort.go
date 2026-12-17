// Package listsort contiene le regole d'ordinamento per colonna degli
// elenchi mostrati da TUI e GUI (job, parti, documenti, task), così le due
// interfacce ordinano allo stesso modo.
package listsort

import (
	"cmp"
	"slices"
	"strings"

	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

// Cmps associa a ogni chiave di colonna un confronto crescente.
type Cmps[T any] map[string]func(a, b *T) int

// Sort ordina in modo stabile secondo la chiave (desc = verso opposto); a
// parità resta l'ordine di partenza. Una chiave sconosciuta non cambia nulla.
func Sort[T any](xs []T, key string, desc bool, cmps Cmps[T]) {
	f := cmps[key]
	if f == nil {
		return
	}
	slices.SortStableFunc(xs, func(a, b T) int {
		r := f(&a, &b)
		if desc {
			return -r
		}
		return r
	})
}

// Text confronta senza distinguere maiuscole; i valori vuoti vanno in fondo.
func Text(a, b string) int {
	if (a == "") != (b == "") {
		if a == "" {
			return 1
		}
		return -1
	}
	return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
}

// Ratio: frazione a/b (0 se b non è positivo).
func Ratio(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// JobLabel: il nome del job, o la query se non ha nome.
func JobLabel(j store.Job) string {
	if j.Name != "" {
		return j.Name
	}
	return j.Query
}

var Jobs = Cmps[store.Job]{
	"id":     func(a, b *store.Job) int { return cmp.Compare(a.ID, b.ID) },
	"status": func(a, b *store.Job) int { return cmp.Compare(a.Status, b.Status) },
	"progress": func(a, b *store.Job) int {
		if c := cmp.Compare(Ratio(a.Fetched, a.Total), Ratio(b.Fetched, b.Total)); c != 0 {
			return c
		}
		return cmp.Compare(a.Fetched, b.Fetched)
	},
	"fetched": func(a, b *store.Job) int { return cmp.Compare(a.Fetched, b.Fetched) },
	"parts": func(a, b *store.Job) int {
		if c := cmp.Compare(Ratio(a.PartsDone, a.Parts), Ratio(b.PartsDone, b.Parts)); c != 0 {
			return c
		}
		return cmp.Compare(a.Parts, b.Parts)
	},
	"name":    func(a, b *store.Job) int { return Text(JobLabel(*a), JobLabel(*b)) },
	"created": func(a, b *store.Job) int { return a.Created.Compare(b.Created) },
	"updated": func(a, b *store.Job) int { return a.Updated.Compare(b.Updated) },
}

var Parts = Cmps[store.Part]{
	"label":    func(a, b *store.Part) int { return Text(a.Label, b.Label) },
	"fetched":  func(a, b *store.Part) int { return cmp.Compare(a.Fetched, b.Fetched) },
	"total":    func(a, b *store.Part) int { return cmp.Compare(a.Total, b.Total) },
	"progress": func(a, b *store.Part) int { return cmp.Compare(Ratio(a.Fetched, a.Total), Ratio(b.Fetched, b.Total)) },
	"done": func(a, b *store.Part) int {
		return cmp.Compare(boolInt(a.Done), boolInt(b.Done))
	},
}

var Docs = Cmps[model.Document]{
	"year": func(a, b *model.Document) int {
		if (a.Year == 0) != (b.Year == 0) { // anno sconosciuto in fondo
			if a.Year == 0 {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.Year, b.Year)
	},
	"cited":    func(a, b *model.Document) int { return cmp.Compare(a.CitedBy, b.CitedBy) },
	"creator":  func(a, b *model.Document) int { return Text(a.Creator, b.Creator) },
	"title":    func(a, b *model.Document) int { return Text(a.Title, b.Title) },
	"source":   func(a, b *model.Document) int { return Text(a.Source, b.Source) },
	"doi":      func(a, b *model.Document) int { return Text(a.DOI, b.DOI) },
	"eid":      func(a, b *model.Document) int { return cmp.Compare(a.EID, b.EID) },
	"enriched": func(a, b *model.Document) int { return cmp.Compare(a.Enriched, b.Enriched) },
}

var Tasks = Cmps[service.TaskInfo]{
	"id":      func(a, b *service.TaskInfo) int { return cmp.Compare(TaskNum(a.ID), TaskNum(b.ID)) },
	"kind":    func(a, b *service.TaskInfo) int { return cmp.Compare(a.Kind, b.Kind) },
	"job":     func(a, b *service.TaskInfo) int { return cmp.Compare(a.JobID, b.JobID) },
	"status":  func(a, b *service.TaskInfo) int { return cmp.Compare(a.Status, b.Status) },
	"started": func(a, b *service.TaskInfo) int { return a.Started.Compare(b.Started) },
	"summary": func(a, b *service.TaskInfo) int { return Text(a.Summary+a.Error, b.Summary+b.Error) },
}

// TaskNum: "t12" -> 12, per ordinare i task numericamente.
func TaskNum(id string) int {
	n := 0
	for _, r := range id {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
		}
	}
	return n
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
