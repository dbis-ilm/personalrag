package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Use case 6: personal documents. Contracts, insurance policies and two
// invoices of one person, each with its own notice period. Cases: look up a
// deadline or an amount, list all notice periods, add up the fixed yearly
// costs (invoices do not count), and write a letter of termination from the
// contract (generate).

const (
	holderName    = "Lena Brandt"
	holderAddress = "Gartenweg 12, 10115 Beispielstadt"

	gymFile        = "fitnessstudio-vertrag.pdf"
	gymMemberNo    = "FA-20817"
	gymName        = "Fitness Aktiv Musterstadt GmbH"
	gymMinTermEnd  = "31. Mai 2027"
	phoneFile      = "handyvertrag-mobilfunk.pdf"
	phoneRenewDate = "31. Januar 2027"
	rentFile       = "mietvertrag-wohnung.pdf"
	carInsFile     = "kfz-versicherung.pdf"
)

// paper is one document of the collection.
type paper struct {
	file, issuer, title string
	paras               []string // lines starting with "# " are headings
	yearCents           int      // yearly cost; 0 for documents that are no fixed cost
	notice              []string // alternative wordings of the notice period; nil if there is none
}

var papers = []paper{
	{
		file: rentFile, issuer: "Wohnbau Musterstadt GmbH", title: "Mietvertrag über Wohnraum",
		yearCents: (78000 + 19000) * 12,
		notice:    []string{"drei Monate", "3 Monate"},
		paras: []string{
			"# § 1 Mietsache und Mietzeit",
			"Die Wohnbau Musterstadt GmbH (Vermieterin) vermietet an " + holderName + " (Mieterin) die Wohnung im 2. Obergeschoss des Hauses Gartenweg 12, 10115 Beispielstadt. Das Mietverhältnis beginnt am 1. April 2022 und läuft auf unbestimmte Zeit.",
			"# § 2 Miete",
			"Die Kaltmiete beträgt 780,00 € im Monat. Die Vorauszahlung auf die Nebenkosten beträgt 190,00 € im Monat. Die Gesamtmiete von 970,00 € ist bis zum dritten Werktag eines Monats zu zahlen.",
			"# § 3 Kaution",
			"Die Mieterin leistet eine Kaution von 2.340,00 €, das entspricht drei Monatskaltmieten.",
			"# § 4 Kündigung",
			"Die Mieterin kann das Mietverhältnis mit einer Frist von drei Monaten zum Ende eines Kalendermonats kündigen. Die Kündigung muss schriftlich erfolgen und spätestens am dritten Werktag des ersten Monats der Frist beim Vermieter eingehen.",
		},
	},
	{
		file: phoneFile, issuer: "FunkNord Mobilfunk AG", title: "Mobilfunkvertrag Tarif Flex 20",
		yearCents: 2999 * 12,
		notice:    []string{"ein Monat", "einem Monat", "einen Monat", "1 Monat"},
		paras: []string{
			"# Vertragsdaten",
			"Kundin: " + holderName + ", " + holderAddress + ". Kundennummer 4471-0932. Tarif Flex 20 mit 20 GB Datenvolumen und Telefonie-Flatrate.",
			"# Preis",
			"Der monatliche Grundpreis beträgt 29,99 €. Einmalig fällt eine Bereitstellungsgebühr von 19,99 € an.",
			"# Laufzeit und Kündigung",
			"Der Vertrag beginnt am 1. März 2025 und hat eine Mindestlaufzeit von 24 Monaten bis zum 28. Februar 2027. Er kann mit einer Frist von einem Monat zum Ende der Mindestlaufzeit gekündigt werden. Wird er nicht bis zum " + phoneRenewDate + " gekündigt, verlängert er sich um jeweils zwölf Monate.",
		},
	},
	{
		file: "haftpflichtversicherung.pdf", issuer: "Nordstern Versicherung AG", title: "Versicherungsschein Privathaftpflicht",
		yearCents: 6480,
		notice:    []string{"sechs Wochen", "6 Wochen"},
		paras: []string{
			"# Versicherungsnehmerin",
			holderName + ", " + holderAddress + ". Versicherungsnummer PH-0388-2291.",
			"# Beitrag",
			"Der Jahresbeitrag für die Privathaftpflichtversicherung beträgt 64,80 € einschließlich Versicherungssteuer. Die Deckungssumme beträgt 10 Millionen Euro pauschal für Personen- und Sachschäden.",
			"# Laufzeit und Kündigung",
			"Das Versicherungsjahr läuft vom 1. Januar bis zum 31. Dezember und verlängert sich jeweils um ein Jahr. Die Kündigung ist mit einer Frist von sechs Wochen zum Ablauf des Versicherungsjahres möglich.",
		},
	},
	{
		file: carInsFile, issuer: "Autoschutz Direkt Versicherung", title: "Versicherungsschein Kfz-Haftpflicht und Teilkasko",
		yearCents: 41250,
		notice:    []string{"vier Wochen", "4 Wochen"},
		paras: []string{
			"# Versicherungsnehmerin",
			holderName + ", " + holderAddress + ". Versicherungsnummer KF-7710-0546. Fahrzeug: Kleinwagen, amtliches Kennzeichen MS-LB 482.",
			"# Beitrag",
			"Der Jahresbeitrag für Kfz-Haftpflicht und Teilkasko mit 150 € Selbstbeteiligung beträgt 412,50 €. Die Schadenfreiheitsklasse ist SF 7.",
			"# Laufzeit und Kündigung",
			"Der Vertrag läuft jeweils vom 1. Januar bis zum 31. Dezember. Die Kündigung muss dem Versicherer mit einer Frist von vier Wochen zum Ablauf, also bis zum 3. Dezember, zugehen.",
		},
	},
	{
		file: gymFile, issuer: gymName, title: "Mitgliedsvertrag",
		yearCents: 3490 * 12,
		notice:    []string{"zwei Wochen", "2 Wochen"},
		paras: []string{
			"# Mitglied",
			holderName + ", " + holderAddress + ". Mitgliedsnummer " + gymMemberNo + ".",
			"# Beitrag",
			"Der Monatsbeitrag beträgt 34,90 €. Er wird zum ersten Werktag eines Monats per Lastschrift eingezogen.",
			"# Laufzeit und Kündigung",
			"Der Vertrag beginnt am 1. Juni 2026. Die Mindestlaufzeit endet am " + gymMinTermEnd + ". Danach verlängert sich der Vertrag monatlich. Die Kündigung ist mit einer Frist von zwei Wochen zum Ende der Mindestlaufzeit oder des laufenden Kalendermonats schriftlich zu erklären.",
		},
	},
	{
		file: "stromvertrag.pdf", issuer: "Stadtwerke Musterstadt", title: "Stromliefervertrag Ökostrom Basis",
		yearCents: 7800 * 12,
		notice:    []string{"acht Wochen", "8 Wochen"},
		paras: []string{
			"# Kundin",
			holderName + ", " + holderAddress + ". Vertragskonto 2290-118-4. Zählernummer 1ESM0034711.",
			"# Abschlag",
			"Der monatliche Abschlag beträgt 78,00 €. Der Arbeitspreis liegt bei 31,2 Cent pro Kilowattstunde, der Grundpreis bei 11,90 € im Monat.",
			"# Laufzeit und Kündigung",
			"Der Vertrag läuft bis zum 31. Dezember 2026 und verlängert sich danach um jeweils ein Jahr. Die Kündigung ist mit einer Frist von acht Wochen zum Ende der Laufzeit möglich.",
		},
	},
	{
		file: "rechnung-zahnarzt-2026-03.pdf", issuer: "Zahnarztpraxis Dr. Keller", title: "Rechnung Nr. 2026-0318",
		paras: []string{
			"# Rechnung",
			"Patientin: " + holderName + ". Behandlung am 12. März 2026: Professionelle Zahnreinigung und Kontrolluntersuchung.",
			"Der Rechnungsbetrag beträgt 186,40 €. Bitte überweisen Sie ihn bis zum 12. April 2026.",
		},
	},
	{
		file: "rechnung-waschmaschine-reparatur.pdf", issuer: "Haushaltsservice Hartmann", title: "Rechnung Nr. 8812",
		paras: []string{
			"# Rechnung",
			"Kundin: " + holderName + ". Reparatur der Waschmaschine am 5. Juni 2026: Austausch der Laugenpumpe, Anfahrt und Arbeitszeit.",
			"Der Rechnungsbetrag beträgt 249,00 €. Zahlbar innerhalb von 14 Tagen ohne Abzug.",
		},
	},
}

func (p paper) layout() *layout {
	l := newLayout(p.issuer)
	l.at(marginL, 11, true, p.issuer)
	l.line(150, 10, false, "Musterstadt, 2026", 14)
	l.line(marginL, 14, true, p.title, 10)
	for _, s := range p.paras {
		if h, ok := strings.CutPrefix(s, "# "); ok {
			l.need(20)
			l.gap(2)
			l.line(marginL, 11, true, h, 7)
			continue
		}
		l.para(10.5, false, s)
	}
	return l
}

func writePapers(dir string) error {
	for _, p := range papers {
		if err := p.layout().writePDF(filepath.Join(dir, p.file), p.title); err != nil {
			return err
		}
	}
	return nil
}

// fixedYearCents adds up what the contracts and policies cost per year;
// invoices are one-off and do not count.
func fixedYearCents() int {
	sum := 0
	for _, p := range papers {
		sum += p.yearCents
	}
	return sum
}

// euros formats cents the German way, "13.831,98".
func euros(cents int) string {
	whole := fmt.Sprint(cents / 100)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s,%02d", b.String(), cents%100)
}

// plainEuros is euros without the thousands separator ("13831,98"), and
// englishEuros the English notation, as models write them.
func plainEuros(cents int) string { return strings.ReplaceAll(euros(cents), ".", "") }
func englishEuros(cents int) string {
	s := strings.ReplaceAll(euros(cents), ".", "\x00")
	return strings.ReplaceAll(strings.ReplaceAll(s, ",", "."), "\x00", ",")
}

// invoiceCents is what the two invoices add to the fixed costs if they are
// counted by mistake.
func invoiceCents() int { return 18640 + 24900 }

// noticeGroups are the notice periods of all contracts, one concept group
// each; the periods differ, so one answer cannot satisfy two groups.
func noticeGroups() [][]string {
	var out [][]string
	for _, p := range papers {
		if p.notice != nil {
			out = append(out, p.notice)
		}
	}
	return out
}

// dates are the ways a model writes a date: "31. Januar 2027", "31.01.2027",
// "31.1.2027".
func dates(day int, month string, num, year int) []string {
	return []string{
		fmt.Sprintf("%d. %s %d", day, month, year),
		fmt.Sprintf("%02d.%02d.%d", day, num, year),
		fmt.Sprintf("%d.%d.%d", day, num, year),
	}
}
