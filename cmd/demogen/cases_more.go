package main

import (
	"fmt"
	"slices"
)

// pageGroup are the ways an answer names a page of the lecture notes.
func pageGroup(page int) []string {
	return []string{fmt.Sprintf("Seite %d", page), fmt.Sprintf("S. %d", page), fmt.Sprintf("page %d", page), fmt.Sprintf("p. %d", page)}
}

// pageGroups has one concept group for each distinct page.
func pageGroups(sections ...string) [][]string {
	var pages []int
	for _, s := range sections {
		if p := scriptSectionPage(s); !slices.Contains(pages, p) {
			pages = append(pages, p)
		}
	}
	var out [][]string
	for _, p := range pages {
		out = append(out, pageGroup(p))
	}
	return out
}

// amountGroup are the ways an answer writes an amount: 13.831,98, 13831,98,
// 13,831.98 and 13831.98.
func amountGroup(cents int) []string {
	return []string{euros(cents), plainEuros(cents), englishEuros(cents), fmt.Sprintf("%d.%02d", cents/100, cents%100)}
}

// moreCases are the cases added after the first four use cases: further
// answer cases, and agent cases that create content (generate), add up
// amounts (calc) or read many documents of a personal collection.
func moreCases() []Case {
	fixed := fixedYearCents()
	carHits, carLookalikes := carFiles(buildOffers())
	const invoiceFileA, invoiceFileB = "rechnung-zahnarzt-2026-03.pdf", "rechnung-waschmaschine-reparatur.pdf"

	return []Case{
		// ---- answer mode ----
		{
			ID: "pruefung-quellen", Folder: "pruefung", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie viele Quellen verlangt der Leitfaden für Abschlussarbeiten mindestens?",
			Expect:   Expect{Documents: []string{guideFile}, Contains: []string{"20"}},
		},
		{
			ID: "pruefung-ki", Folder: "pruefung", Mode: "answer", BenchmarkOnly: true,
			Question: "Muss ich in meiner Bachelorarbeit angeben, wenn ich generative KI benutzt habe, und wo?",
			Expect:   Expect{Documents: []string{regulationsFile}, MinConcepts: 1, Concepts: [][]string{{"Erklärung"}}},
			Note:     "Only the regulations (§ 12 (5)) say it: in the declaration of authorship.",
		},
		{
			ID: "skript-isolation", Folder: "skript", Mode: "answer", BenchmarkOnly: true,
			Question: "Welche Anomalien verhindert die Isolationsstufe Read Committed, und welche bleiben möglich?",
			Expect: Expect{
				Documents: []string{scriptFile}, MinConcepts: 2,
				Concepts: [][]string{{"dirty read", "Dirty Read", "schmutziges Lesen", "Lesen nicht festgeschriebener"}, {"non-repeatable", "nicht wiederholbar", "nicht-wiederholbar"}},
			},
			Note: "English notes, German question: Read Committed prevents dirty reads but allows non-repeatable reads.",
		},
		{
			ID: "skript-2pl-vs-2pc", Folder: "skript", Mode: "answer", BenchmarkOnly: true,
			Question: "Was ist der Unterschied zwischen Two-Phase Locking und Two-Phase Commit?",
			Expect: Expect{
				Documents: []string{scriptFile}, MinConcepts: 3,
				Concepts: [][]string{{"Sperr", "lock"}, {"Koordinator", "coordinator"}, {"serialisierbar", "serializab"}, {"verteilt", "distributed", "mehrere Standorte", "Standorten"}},
			},
			Note: "Chapter 3 (locks, serializability) against chapter 6 (distributed commit with a coordinator); an answer must keep the two apart.",
		},
		{
			ID: "skript-2pl-seite-dokument", Folder: "skript", Mode: "answer", Document: scriptFile, BenchmarkOnly: true,
			Question: "Auf welcher Seite wird das Zwei-Phasen-Sperrprotokoll (Two-Phase Locking) erklärt?",
			Expect:   Expect{Documents: []string{scriptFile}, MinConcepts: 1, Concepts: pageGroups("3.3")},
			Note:     "\"Ask about this document\": the same question as skript-2pl-seite, searched in the one file only. Two-phase commit (chapter 6) is a different protocol.",
		},
		{
			ID: "pruefung-quellen-dokument", Folder: "pruefung", Mode: "answer", Document: guideFile, BenchmarkOnly: true,
			Question: "Wie viele Quellen verlangt dieses Dokument mindestens?",
			Expect:   Expect{Documents: []string{guideFile}, Contains: []string{"20"}},
			Note:     "\"Ask about this document\": \"this document\" is the guide for theses, so the question names no topic of its own; the search is limited to that file.",
		},
		{
			ID: "pruefung-regeln-dokument", Folder: "pruefung", Mode: "agent", Document: thesisFile, BenchmarkOnly: true,
			Question: "Bewerte dieses Dokument anhand der Regeln aus der Sammlung. Nenne für jede Regel, ob sie eingehalten ist, mit Begründung.",
			Expect: Expect{
				Concepts: [][]string{
					{fmt.Sprint(thesisTextPages), fmt.Sprint(thesisBodyPages)},
					{"Eigenständigkeitserklärung", "Selbstständigkeitserklärung", "Selbständigkeitserklärung", "eidesstattliche Erklärung"},
					{fmt.Sprintf("%d Quellen", thesisSources), fmt.Sprintf("%d Einträge", thesisSources), fmt.Sprintf("%d Literatur", thesisSources), "zwölf", fmt.Sprintf("nur %d", thesisSources), fmt.Sprintf("%d Titel", thesisSources), fmt.Sprintf("%d Referenzen", thesisSources), fmt.Sprintf("%d Werke", thesisSources), fmt.Sprintf("%d Publikationen", thesisSources)},
				},
				MinConcepts: 3,
			},
			Note: "\"Rate this document\" as in the app's \"Ask about this document\" with the agent: the task names neither the thesis nor the rule documents, so the agent has to find the rules in the collection (list_documents, then check) and take the thesis from the document scope. Same three violations as pruefung-regeln.",
		},
		{
			ID: "unterlagen-miete-frist", Folder: "unterlagen", Mode: "answer", BenchmarkOnly: true,
			Question: "Welche Kündigungsfrist gilt für meine Wohnung?",
			Expect:   Expect{Documents: []string{rentFile}, MinConcepts: 1, Concepts: [][]string{{"drei Monate", "3 Monate"}}},
		},
		{
			ID: "unterlagen-handy-verlaengerung", Folder: "unterlagen", Mode: "answer",
			Question: "Bis wann muss ich meinen Handyvertrag kündigen, damit er sich nicht verlängert?",
			Expect:   Expect{Documents: []string{phoneFile}, MinConcepts: 1, Concepts: [][]string{dates(31, "Januar", 1, 2027)}},
			Note:     "The end of the minimum term is 28 February 2027, but the contract names 31 January as the date after which it renews.",
		},
		{
			ID: "unterlagen-kfz-beitrag", Folder: "unterlagen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie hoch ist der Jahresbeitrag meiner Kfz-Versicherung?",
			Expect:   Expect{Documents: []string{carInsFile}, Distractors: []string{"haftpflichtversicherung.pdf"}, Contains: []string{"412,50"}},
			Note:     "The private liability policy has a yearly premium as well (64,80 €).",
		},
		{
			ID: "unterlagen-rechnungen", Folder: "unterlagen", Mode: "search", BenchmarkOnly: true,
			Question: "Rechnungsbetrag",
			Expect:   Expect{Documents: []string{invoiceFileA, invoiceFileB}},
		},

		// ---- agent mode ----
		{
			ID: "unterlagen-fristen", Folder: "unterlagen", Mode: "agent",
			Question: "Erstelle mir eine Tabelle aller meiner Verträge und Versicherungen mit der jeweiligen Kündigungsfrist.",
			Expect:   Expect{Concepts: noticeGroups(), MinConcepts: len(noticeGroups())},
			Note:     "Six contracts and policies, each with a different period (three months, one month, six weeks, four weeks, two weeks, eight weeks); the two invoices are no contracts.",
		},
		{
			ID: "unterlagen-fixkosten", Folder: "unterlagen", Mode: "agent",
			Question: "Wie hoch sind meine festen Kosten pro Jahr für Miete einschließlich Nebenkosten, Mobilfunk, Versicherungen, Fitnessstudio und Strom? Rechnungen zählen nicht.",
			Expect:   Expect{Concepts: [][]string{amountGroup(fixed)}, MinConcepts: 1, Excludes: []string{euros(fixed + invoiceCents())}},
			Note: fmt.Sprintf("Monthly amounts times twelve, yearly amounts as they are: %s € in total. Adding the two invoices (%s €) is wrong. The case checks that the agent adds up with calc and not by hand.",
				euros(fixed), euros(fixed+invoiceCents())),
		},
		{
			ID: "unterlagen-kuendigungsschreiben", Folder: "unterlagen", Mode: "agent", TextLocal: true,
			Question: "Schreibe mir ein Kündigungsschreiben für meinen Fitnessstudio-Vertrag zum Ende der Mindestlaufzeit.",
			Expect: Expect{
				Concepts:    [][]string{{gymMemberNo}, {"Fitness Aktiv"}, {holderName}, {"Kündigung"}, dates(31, "Mai", 5, 2027)},
				MinConcepts: 5,
				Excludes:    []string{"FunkNord", "Nordstern", "Autoschutz", "Stadtwerke", "Wohnbau"},
			},
			Note: "Runs with \"document text stays on this computer\": the agent cannot read the contract itself, generate (or extract) must supply the member number, the studio and the end of the minimum term. Details of other contracts must not appear in the letter.",
		},
		{
			ID: "skript-zusammenfassung", Folder: "skript", Mode: "agent", BenchmarkOnly: true,
			Question: "Fasse Kapitel 4 (Index Structures) des Vorlesungsskripts Database Systems in fünf Stichpunkten zusammen und nenne für jeden Punkt die Seite im Skript.",
			Expect: Expect{
				Concepts:    append([][]string{{"B+"}, {"Hash"}, {"Bitmap"}, {"Blätter", "leaves", "Blattknoten"}}, pageGroups("4.1", "4.2", "4.3")...),
				MinConcepts: 5,
				Excludes:    []string{"ACID", "deadlock", "two-phase", "Zwei-Phasen", "hash join", "nested-loop", "Normalform"},
			},
			Note: "generate over chapter 4 (pages from the notes); terms from other chapters must not appear, and the pages must be those of sections 4.1 to 4.3.",
		},
		{
			ID: "skript-pruefungsfragen-optimierung", Folder: "skript", Mode: "agent", BenchmarkOnly: true, TextLocal: true,
			Question: "Erstelle 4 Prüfungsfragen mit Musterlösungen zu Kapitel 5 (Query Processing) des Vorlesungsskripts Database Systems.",
			Expect: Expect{
				Concepts: [][]string{
					{"optimizer", "Optimierer", "Optimierung"}, {"nested-loop", "nested loop", "Nested-Loop"}, {"sort-merge", "Sort-Merge"},
					{"hash join", "Hash-Join"}, {"cost model", "Kostenmodell"}, {"histogram", "Histogramm"},
					{"dynamic programming", "dynamische Programmierung"}, {"selection", "Selektion"},
				},
				MinConcepts:  4,
				Excludes:     []string{"ACID", "deadlock", "B+-", "two-phase", "Zwei-Phasen", "normal form", "Normalform", "CAP"},
				MinQuestions: 4,
			},
			Note: "As skript-pruefungsfragen, for chapter 5, and with \"document text stays on this computer\": without read_document, only generate (or extract) can bring the text to exam questions.",
		},
		{
			ID: "skript-erklaerung-2pl", Folder: "skript", Mode: "agent", BenchmarkOnly: true,
			Question: "Erkläre mir das Two-Phase-Locking-Protokoll so, dass es auch ein Studienanfänger versteht, und nenne die Seite im Skript.",
			Expect: Expect{
				Concepts:    append([][]string{{"Sperre", "lock"}, {"Wachstumsphase", "growing"}, {"Schrumpfphase", "shrinking"}, {"serialisierbar", "serializab"}}, pageGroups("3.3")...),
				MinConcepts: 4,
				Excludes:    []string{"two-phase commit", "2PC", "Koordinator", "coordinator"},
			},
			Note: "generate with an explanation for beginners; the notes are in English, the task in German. Two-phase commit (chapter 6) is a different protocol.",
		},

		// ---- other words than the document's ----
		{
			ID: "angebote-firmenwagen-suche", Folder: "angebote", Mode: "search", BenchmarkOnly: true,
			Question: "Firmenwagen",
			Expect:   Expect{Documents: carHits, Distractors: carLookalikes},
			Note:     "As angebote-dienstwagen-suche, with another word for the same thing: only some offers say Firmenwagen.",
		},
		{
			ID: "angebote-firmenauto-suche", Folder: "angebote", Mode: "search", BenchmarkOnly: true,
			Question: "Firmenauto",
			Expect:   Expect{Documents: carHits, Distractors: carLookalikes},
			Note:     "No offer says Firmenauto; the search has to find the nine company cars through the meaning.",
		},
		{
			ID: "unterlagen-vorauszahlung-strom", Folder: "unterlagen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie hoch ist meine monatliche Vorauszahlung für Strom?",
			Expect:   Expect{Documents: []string{"stromvertrag.pdf"}, Distractors: []string{rentFile}, Contains: []string{"78,00"}},
			Note:     "The contract calls it Abschlag; the rental contract has a Vorauszahlung as well (for the service charges).",
		},
		{
			ID: "unterlagen-autoversicherung", Folder: "unterlagen", Mode: "answer", BenchmarkOnly: true,
			Question: "Was kostet meine Autoversicherung im Jahr?",
			Expect:   Expect{Documents: []string{carInsFile}, Distractors: []string{"haftpflichtversicherung.pdf"}, Contains: []string{"412,50"}},
			Note:     "The policy says Kfz-Haftpflicht und Teilkasko, not Auto.",
		},
		{
			ID: "unterlagen-smartphone-ende", Folder: "unterlagen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wann läuft mein Smartphone-Vertrag aus?",
			Expect:   Expect{Documents: []string{phoneFile}, MinConcepts: 1, Concepts: [][]string{dates(28, "Februar", 2, 2027)}},
			Note:     "The contract is a Mobilfunkvertrag with a Mindestlaufzeit.",
		},
		{
			ID: "unterlagen-sportstudio-bindung", Folder: "unterlagen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie lange bin ich an mein Sportstudio gebunden?",
			Expect:   Expect{Documents: []string{gymFile}, MinConcepts: 1, Concepts: [][]string{dates(31, "Mai", 5, 2027)}},
			Note:     "The contract is a Mitgliedsvertrag of a Fitnessstudio; the binding is its Mindestlaufzeit.",
		},
		{
			ID: "skript-verklemmung", Folder: "skript", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie erkennt ein Datenbanksystem Verklemmungen?",
			Expect: Expect{
				Documents: []string{scriptFile}, MinConcepts: 2,
				Concepts: [][]string{{"wait-for", "Wartegraph", "Warte-Graph"}, {"Zyklus", "cycle", "Zyklen"}},
			},
			Note: "English notes say deadlock and wait-for graph; the question says Verklemmung.",
		},
	}
}
