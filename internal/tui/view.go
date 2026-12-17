package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/version"
)

// trunc taglia a n colonne di schermo (non a n caratteri: i CJK ne occupano 2).
func trunc(s string, n int) string {
	if n <= 0 {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
	return runewidth.Truncate(s, n, "…")
}

func pad(s string, n int) string {
	if l := lipgloss.Width(s); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}

func (m *Model) View() string {
	if m.w == 0 {
		return "avvio…"
	}
	m.hdrs = m.hdrs[:0]
	return clip(m.view(), m.w, m.h)
}

// bodyTop: riga dello schermo in cui inizia il corpo (dopo titolo e schede).
const bodyTop = 2

// clip garantisce che nessuna riga superi il terminale (anche le finestre
// sovrapposte e il titolo) e che le righe non siano più dell'altezza.
func clip(s string, w, h int) string {
	ls := strings.Split(s, "\n")
	if h > 0 && len(ls) > h {
		ls = ls[:h]
	}
	for i, l := range ls {
		ls[i] = ansi.Truncate(l, w, "…")
	}
	return strings.Join(ls, "\n")
}

func (m *Model) view() string {
	var b strings.Builder
	b.WriteString(stTitle.Render(version.Banner()) + "\n")
	b.WriteString(m.tabs() + "\n")
	body := m.body()
	lines := strings.Split(body, "\n")
	room := m.h - 4
	if room < 3 {
		room = 3
	}
	if len(lines) > room {
		lines = lines[:room]
	}
	for len(lines) < room {
		lines = append(lines, "")
	}
	for i, ln := range lines { // nessuna riga deve superare il terminale
		lines[i] = ansi.Truncate(ln, m.w, "…")
	}
	b.WriteString(strings.Join(lines, "\n") + "\n")
	b.WriteString(m.footer())
	out := b.String()
	if m.help {
		box := stBox.Width(min(m.w-4, 86)).Render(stTitle.Render("Comandi") + "\n\n" + helpText + "\n\n" + stDim.Render("un tasto qualsiasi per chiudere"))
		return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, box)
	}
	if m.errDlg != "" {
		box := stBox.BorderForeground(lipgloss.Color("196")).Width(min(m.w-6, 70)).
			Render(stErr.Render("Errore") + "\n\n" + m.errDlg + "\n\n" + stDim.Render("Invio per chiudere"))
		return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, box)
	}
	return out
}

func (m *Model) tabs() string {
	cur := m.sc
	if cur == scJobDetail {
		cur = scJobs
	}
	if cur == scDocDetail {
		cur = m.prev
	}
	var t []string
	for i, n := range tabNames {
		lbl := fmt.Sprintf("%d %s", i+1, n)
		if screen(i) == cur {
			t = append(t, stTabOn.Render(lbl))
		} else {
			t = append(t, stTabOff.Render(lbl))
		}
	}
	running := 0
	for _, ts := range m.tasks {
		if ts.Status == service.TaskRunning {
			running++
		}
	}
	extra := ""
	if running > 0 {
		extra = stWarn.Render(fmt.Sprintf("  ● %d task in corso", running))
	}
	return strings.Join(t, "") + extra
}

func (m *Model) footer() string {
	help := ""
	switch {
	case m.dp != nil:
		help = "↑↓ scegli · Invio apri o usa · ← o Backspace cartella superiore · n nuova sottocartella · Esc annulla"
	case m.fm != nil:
		help = m.formHelp()
	case m.ask != nil:
		help = "s conferma · un altro tasto annulla"
	case m.sc == scJobs:
		help = "? aiuto · n nuovo · m modifica · c duplica · x avvia · R riesegui · e arricchisci · f full text · o cartella · w esporta · F formati · d elimina · s/S ordine"
	case m.sc == scJobDetail:
		help = "m modifica · c duplica · x avvia · R riesegui · e arricchisci · f full text · o cartella · w esporta · F formati · d elimina · s/S ordine parti · Esc indietro"
	case m.sc == scDocs:
		help = "/ cerca · s/S ordine · c citazioni · a arricchiti · p PDF · J job · x azzera · ←→ pagine · w esporta · Invio dettaglio"
	case m.sc == scDocDetail:
		help = "↑↓ PgSu/PgGiù scorri · s salva full text · Esc indietro"
	case m.sc == scSearch && m.sedit:
		help = "scrivi la query · Invio cerca · Esc fine modifica (poi 1-4, e, v, l…) · Tab scheda successiva"
	case m.sc == scSearch:
		help = "? aiuto · / nuova query · Invio dettaglio · s/S ordine · e stima · v vista · l quanti · n crea job"
	case m.sc == scInfo:
		help = "? aiuto · ↑↓ task · s/S ordine · c annulla task · u azzera quote · r aggiorna"
	}
	st := m.status
	if st == "" {
		st = " "
	}
	return trunc(st, m.w) + "\n" + stDim.Render(trunc(help, m.w))
}

const helpText = `Schede: 1 Job · 2 Documenti · 3 Cerca · 4 Stato (anche Tab o clic sulla scheda)
Ovunque: ? aiuto · q esci · ↑↓ (o j k, rotella) muovi · g/G inizio/fine
Elenchi: s ordina per la colonna successiva · S inverte il verso · clic sull'intestazione

Job: n nuovo (procedura guidata) · m modifica · c duplica · R riesegui dall'inizio
     x avvia o riprendi · e arricchisci · f full text · o cartella di output
     w esporta su file · F formati di esportazione automatica · d elimina · Invio dettaglio
Documenti: / testo · c citazioni minime · a arricchiti · p con PDF · J filtra per job
     x azzera filtri · ←→ pagine · Invio dettaglio · w esporta
Dettaglio documento: s salva il full text · PgSu/PgGiù scorri · Esc indietro
Cerca: / scrivi la query · Invio cerca · e stima · v vista · l numero di risultati
     Invio su un risultato: dettaglio · n crea job
Stato: ↑↓ scegli task e vedi il log · c annulla · u azzera lo stato delle quote

Moduli: Tab/↑↓ campo · ←→ o spazio scelta · spazio casella · Invio avanti
     Ctrl+S conferma · Esc annulla · Ctrl+O sfoglia le cartelle
Procedura guidata: Invio/PgGiù passo successivo · Esc/PgSu passo precedente · Ctrl+T conta
Uscendo con task in corso (in locale) vengono interrotti: lo stato è salvato.`

func (m *Model) body() string {
	switch {
	case m.dp != nil:
		return m.dirView()
	case m.fm != nil:
		return m.formSpecView()
	case m.sc == scJobs:
		return m.jobsView()
	case m.sc == scJobDetail:
		return m.jobDetailView()
	case m.sc == scDocs:
		return m.docsView()
	case m.sc == scDocDetail:
		return m.docDetailView()
	case m.sc == scSearch:
		return m.searchView()
	default:
		return m.infoView()
	}
}

// bodyRoom: righe disponibili per il corpo della schermata.
func (m *Model) bodyRoom() int { return max(3, m.h-4) }

// visible restituisce l'intervallo di n righe da mostrare in room righe,
// tenendo visibile il cursore cur (al centro quando possibile).
func visible(cur, n, room int) (from, to int) {
	if room <= 0 || n <= 0 {
		return 0, 0
	}
	if n <= room {
		return 0, n
	}
	from = cur - room/2
	from = max(0, min(from, n-room))
	return from, from + room
}

func statusStyle(s string) string {
	switch s {
	case "done":
		return stOK.Render(s)
	case "error":
		return stErr.Render(s)
	case "paused_quota", "paused":
		return stWarn.Render(s)
	}
	return s
}

func (m *Model) jobsView() string {
	if len(m.jobs) == 0 {
		return stDim.Render("Nessun job. Premi n per crearne uno, oppure usa la scheda Cerca.")
	}
	var b strings.Builder
	cols := visibleCols(jobCols(), m.w)
	ws := widths(cols, m.w)
	b.WriteString(m.header("jobs", cols, ws, m.jsort, bodyTop+lines(&b)) + "\n")
	from, to := visible(m.jcur, len(m.jobs), m.bodyRoom()-lines(&b))
	for i := from; i < to; i++ {
		j := m.jobs[i]
		vals := []string{fmt.Sprint(j.ID), j.Status, fmtProgress(j.Fetched, j.Total), fmt.Sprintf("%d/%d", j.PartsDone, j.Parts), jobLabel(j), fmtTime(j.Updated)}
		b.WriteString(row(cols, ws, vals[:len(cols)], i == m.jcur, m.w) + "\n")
	}
	return b.String()
}

func bar(done, total, w int) string {
	if total <= 0 || w < 4 {
		return strings.Repeat("░", max(w, 0))
	}
	n := done * w / total
	if n > w {
		n = w
	}
	return strings.Repeat("█", n) + strings.Repeat("░", w-n)
}

func (m *Model) jobDetailView() string {
	d := m.detail
	if d == nil {
		return "caricamento…"
	}
	j := d.Job
	var b strings.Builder
	b.WriteString(stTitle.Render(fmt.Sprintf("Job %d  %s", j.ID, j.Name)) + "  " + statusStyle(j.Status) + "\n")
	b.WriteString(trunc("Query: "+j.Query, m.w) + "\n")
	split := map[string]string{"none": "nessuna", "year": "per anno"}[j.Split]
	if j.Split == "year" && j.YearFrom > 0 {
		split += fmt.Sprintf(" (%d–%d)", j.YearFrom, j.YearTo)
	}
	b.WriteString(fmt.Sprintf("Vista: %s  Divisione: %s  Creato: %s  Aggiornato: %s\n", j.View, split, fmtTime(j.Created), fmtTime(j.Updated)))
	if j.OutputDir != "" {
		b.WriteString(trunc("Output: "+j.OutputDir, m.w) + "\n")
	} else {
		b.WriteString(stDim.Render("Output: cartella predefinita") + "\n")
	}
	if len(j.ExportFormats) > 0 {
		b.WriteString("Esportazione automatica: " + strings.Join(j.ExportFormats, ", ") + "\n")
	}
	if j.Error != "" {
		b.WriteString(stErr.Render(trunc("Errore: "+j.Error, m.w)) + "\n")
	}
	if !j.ResumeAt.IsZero() && j.Status == "paused_quota" {
		b.WriteString(stWarn.Render("Ripresa possibile dopo il reset: "+fmtTime(j.ResumeAt)) + "\n")
	}
	b.WriteString(fmt.Sprintf("Documenti: %d  arricchiti: %d  non disponibili: %d  riferimenti: %d\n\n",
		d.Stats.Docs, d.Stats.Enriched, d.Stats.Unavailable, d.Stats.Refs))
	cols := partCols
	ws := widths(cols, m.w)
	ws[len(ws)-1] = max(4, min(32, m.w-ws[0]-ws[1]-ws[2]-3))
	b.WriteString(m.header("parts", cols, ws, m.psort, bodyTop+lines(&b)) + "\n")
	pfrom, pto := visible(0, len(d.Parts), m.bodyRoom()-lines(&b))
	if pto < len(d.Parts) { // riga di riepilogo per le parti non visibili
		pto = max(pfrom, pto-1)
	}
	for _, p := range d.Parts[pfrom:pto] {
		label := p.Label
		if p.Done {
			label = "✓ " + label
		}
		total := "?"
		if p.Total >= 0 {
			total = fmt.Sprint(p.Total)
		}
		b.WriteString(row(cols, ws, []string{label, fmt.Sprint(p.Fetched), total, bar(p.Fetched, p.Total, ws[3])}, false, m.w) + "\n")
	}
	if pto < len(d.Parts) {
		done := 0
		for _, p := range d.Parts[pto:] {
			if p.Done {
				done++
			}
		}
		b.WriteString(stDim.Render(fmt.Sprintf("  … altre %d parti (%d completate)", len(d.Parts)-pto, done)) + "\n")
	}
	return b.String()
}

func (m *Model) docsView() string {
	var b strings.Builder
	cols := visibleCols(docCols, m.w)
	st := docSort(m.dq.Sort)
	f := []string{"ordine " + sortLabel(docCols, st)}
	if m.dq.JobID > 0 {
		f = append(f, fmt.Sprintf("job %d", m.dq.JobID))
	}
	if m.dq.Text != "" {
		f = append(f, "testo «"+m.dq.Text+"»")
	}
	if m.dq.MinCited > 0 {
		f = append(f, fmt.Sprintf("citazioni ≥ %d", m.dq.MinCited))
	}
	if m.dq.Enriched != "" {
		f = append(f, "arricchiti: "+yn(m.dq.Enriched))
	}
	if m.dq.HasPDF != "" {
		f = append(f, "PDF: "+yn(m.dq.HasPDF))
	}
	if m.dedit {
		b.WriteString("Filtro: " + m.dfilter.view(m.w-10, true) + "\n")
	} else {
		b.WriteString(stDim.Render(trunc(strings.Join(f, " · "), m.w)) + "\n")
	}
	if m.dpage == nil {
		return b.String() + "caricamento…"
	}
	tot := m.dpage.Total
	if tot == 0 {
		return b.String() + stDim.Render("Nessun documento con questi filtri.")
	}
	b.WriteString(stDim.Render(fmt.Sprintf("%d–%d di %d", m.dq.Offset+1, m.dq.Offset+len(m.dpage.Docs), tot)) + "\n")
	ws := widths(cols, m.w)
	b.WriteString(m.header("docs", cols, ws, st, bodyTop+lines(&b)) + "\n")
	dfrom, dto := visible(m.dcur, len(m.dpage.Docs), m.bodyRoom()-lines(&b))
	for i := dfrom; i < dto; i++ {
		d := m.dpage.Docs[i]
		e := " "
		switch d.Enriched {
		case 1:
			e = "✓"
		case 2:
			e = "–"
		}
		vals := []string{e, yearStr(d.Year), fmt.Sprint(d.CitedBy), d.Creator, d.Title, d.Source}
		b.WriteString(row(cols, ws, vals[:len(cols)], i == m.dcur, m.w) + "\n")
	}
	return b.String()
}

func yearStr(y int) string {
	if y <= 0 {
		return "-"
	}
	return fmt.Sprint(y)
}

func yn(s string) string {
	if s == "yes" {
		return "sì"
	}
	return "no"
}

func (m *Model) docDetailView() string {
	d := m.doc
	if d == nil {
		return ""
	}
	var l []string
	w := max(20, m.w-2)
	wrap := func(s string) {
		for _, p := range strings.Split(s, "\n") {
			r := []rune(p)
			for len(r) > w {
				cut := w
				for i := w; i > w/2; i-- {
					if r[i] == ' ' {
						cut = i
						break
					}
				}
				l = append(l, string(r[:cut]))
				r = []rune(strings.TrimLeft(string(r[cut:]), " "))
			}
			l = append(l, string(r))
		}
	}
	doc := d.Doc
	l = append(l, stTitle.Render(trunc(doc.Title, m.w)))
	wrap(fmt.Sprintf("%s — %s (%d)", doc.Creator, doc.Source, doc.Year))
	wrap(fmt.Sprintf("EID %s  DOI %s  citato %d volte  %s", doc.EID, doc.DOI, doc.CitedBy, map[bool]string{true: "open access", false: ""}[doc.OpenAccess]))
	if len(doc.Authors) > 0 {
		var a []string
		for _, x := range doc.Authors {
			a = append(a, x.Name)
		}
		wrap("Autori: " + strings.Join(a, "; "))
	} else if doc.Creator != "" {
		wrap("Autore principale: " + doc.Creator + " (l'elenco completo arriva con l'arricchimento o con la vista COMPLETE)")
	}
	if len(doc.Keywords) > 0 {
		wrap("Parole chiave: " + strings.Join(doc.Keywords, "; "))
	}
	for _, f := range d.Files {
		wrap(fmt.Sprintf("File %s: %s", f.Fmt, f.Status))
	}
	l = append(l, "")
	if doc.Abstract != "" {
		l = append(l, stDim.Render("Abstract"))
		wrap(doc.Abstract)
	} else if doc.Enriched == 2 {
		l = append(l, stWarn.Render("Abstract e riferimenti non disponibili su Scopus per questo documento."))
	} else if doc.Enriched == 0 {
		l = append(l, stDim.Render("Non ancora arricchito: abstract e riferimenti mancanti (premi e nella scheda Job)."))
	}
	if len(doc.Refs) > 0 {
		l = append(l, "", stDim.Render(fmt.Sprintf("Riferimenti (%d)", len(doc.Refs))))
		for _, r := range doc.Refs {
			wrap(fmt.Sprintf("[%d] %s %s %s %s", r.Idx, r.Authors, r.Title, r.Source, r.Year))
		}
	}
	room := max(3, m.h-4)
	m.dscroll = min(m.dscroll, max(0, len(l)-room))
	end := min(len(l), m.dscroll+room)
	return strings.Join(l[m.dscroll:end], "\n")
}

func (m *Model) searchView() string {
	var b strings.Builder
	b.WriteString("Query Scopus: " + m.sq.view(m.w-16, m.sedit) + "\n")
	b.WriteString(stDim.Render(fmt.Sprintf("vista %s (v) · risultati da mostrare %d (l)", searchViews[m.sview], searchLimits[m.slimit])) + "\n")
	if m.sbusy {
		b.WriteString(stWarn.Render("in corso…") + "\n")
	}
	if m.sinfo != "" {
		b.WriteString(wrapText(m.sinfo, m.w) + "\n")
	}
	if m.sres == nil {
		b.WriteString("\n" + stDim.Render("Esempio: TITLE-ABS-KEY(\"machine learning\") AND AFFILCOUNTRY(Italy)"))
		return b.String()
	}
	b.WriteString(stDim.Render(fmt.Sprintf("%d risultati totali, mostrati %d. Invio: dettaglio · n: job di estrazione completa.", m.sres.Total, len(m.sres.Docs))) + "\n")
	cols := visibleCols(searchCols, m.w)
	ws := widths(cols, m.w)
	b.WriteString(m.header("search", cols, ws, m.ssort, bodyTop+lines(&b)) + "\n")
	from, to := visible(m.scur, len(m.sres.Docs), m.bodyRoom()-lines(&b))
	for i := from; i < to; i++ {
		d := m.sres.Docs[i]
		vals := []string{yearStr(d.Year), fmt.Sprint(d.CitedBy), d.Creator, d.Title, d.Source}
		b.WriteString(row(cols, ws, vals[:len(cols)], i == m.scur, m.w) + "\n")
	}
	return b.String()
}

func (m *Model) infoView() string {
	var b strings.Builder
	b.WriteString(stTitle.Render("Quote") + "\n")
	if len(m.quota) == 0 {
		b.WriteString(stDim.Render("nessuna quota ancora nota (compare dopo la prima chiamata)") + "\n")
	}
	for _, q := range m.quota {
		b.WriteString(fmt.Sprintf("  %-12s %d/%d residue  reset %s\n", q.API, q.Remaining, q.Limit, fmtTime(q.Reset)))
	}
	if m.stats != nil {
		s := m.stats.Docs
		b.WriteString("\n" + stTitle.Render("Archivio") + "\n")
		b.WriteString(fmt.Sprintf("  documenti %d · arricchiti %d · non disponibili %d · riferimenti %d\n", s.Docs, s.Enriched, s.Unavailable, s.Refs))
		for f, byst := range m.stats.Files {
			var p []string
			for st, n := range byst {
				p = append(p, fmt.Sprintf("%s %d", st, n))
			}
			b.WriteString(fmt.Sprintf("  file %s: %s\n", f, strings.Join(p, ", ")))
		}
	}
	b.WriteString("\n" + stTitle.Render("Task") + "\n")
	if len(m.tasks) == 0 {
		b.WriteString(stDim.Render("  nessun task in questa sessione del server") + "\n")
	}
	if len(m.tasks) > 0 {
		ws := widths(taskCols, m.w)
		b.WriteString(m.header("tasks", taskCols, ws, m.tsort, bodyTop+lines(&b)) + "\n")
		tfrom, tto := visible(m.logTask, len(m.tasks), min(8, max(1, m.bodyRoom()-lines(&b)-4)))
		for i := tfrom; i < tto; i++ {
			t := m.tasks[i]
			job := ""
			if t.JobID > 0 {
				job = fmt.Sprint(t.JobID)
			}
			b.WriteString(row(taskCols, ws, []string{t.ID, t.Kind, job, t.Status, fmtTime(t.Started), t.Summary + t.Error}, i == m.logTask, m.w) + "\n")
		}
	}
	if len(m.log) > 0 {
		b.WriteString("\n" + stDim.Render("Log") + "\n")
		from := max(0, len(m.log)-8)
		for _, ln := range m.log[from:] {
			b.WriteString("  " + trunc(ln, m.w-2) + "\n")
		}
	}
	return b.String()
}

func lipglossWidth(s string) int { return lipgloss.Width(s) }

// lines conta le righe già scritte in b.
func lines(b *strings.Builder) int { return strings.Count(b.String(), "\n") }

// wrapText va a capo sulle parole entro w colonne.
func wrapText(t string, w int) string {
	w = max(20, w)
	var out []string
	for _, par := range strings.Split(t, "\n") { // gli a capo voluti restano
		line := ""
		for _, word := range strings.Fields(par) {
			if line != "" && runewidth.StringWidth(line)+1+runewidth.StringWidth(word) > w {
				out = append(out, line)
				line = word
			} else if line == "" {
				line = word
			} else {
				line += " " + word
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
