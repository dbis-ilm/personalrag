package main

import (
	"fmt"
	"path/filepath"
)

// Use case 7: regulations with the same structure. Three "Besondere
// Bestimmungen" share every paragraph and almost every sentence and differ
// in the figures, the degree programme and the version. A system has to
// pick the right document for a question; passages of the other two look
// alike and answer it with the wrong figure. Only the document name and
// the validity line tell them apart.

const ordersFolder = "ordnungen"

type order struct {
	file    string
	program string // "Bachelorstudiengang Informatik"
	degree  string // "Bachelorarbeit" or "Masterarbeit"
	version string // "Fassung 2026"
	valid   string // validity of the version
	weeks   int    // time to write the thesis
	credits int    // credit points of the thesis
	free    string // "vierten": free attempt until the end of this semester
	freeNo  string // the same as a figure: "4."
	improve int    // exams that may be repeated to improve the grade
}

var orders = []order{
	{"pruefungsordnung-informatik-bsc-2026.pdf", "Bachelorstudiengang Informatik", "Bachelorarbeit", "Fassung 2026", "Sie gilt für Studierende mit Studienbeginn ab dem Wintersemester 2026/27.", 12, 12, "vierten", "4.", 3},
	{"pruefungsordnung-datascience-msc-2026.pdf", "Masterstudiengang Data Science", "Masterarbeit", "Fassung 2026", "Sie gilt für Studierende mit Studienbeginn ab dem Wintersemester 2026/27.", 24, 30, "dritten", "3.", 4},
	{"pruefungsordnung-informatik-bsc-2022.pdf", "Bachelorstudiengang Informatik", "Bachelorarbeit", "Fassung 2022", "Sie gilt für Studierende mit Studienbeginn bis zum Sommersemester 2026.", 10, 10, "fünften", "5.", 2},
}

func (o order) doc() rulesDoc {
	return rulesDoc{
		title: fmt.Sprintf("Besondere Bestimmungen für den %s (%s)", o.program, o.version),
		paras: []string{
			"Hochschule Musterstadt. Ergänzung zur Prüfungs- und Studienordnung mit Allgemeinen Bestimmungen. " + o.valid,
			"§ 12 " + o.degree,
			fmt.Sprintf("(1) Die %s soll zeigen, dass die Kandidatin oder der Kandidat ein Problem des Fachs innerhalb einer vorgegebenen Frist selbstständig nach wissenschaftlichen Methoden bearbeiten kann.", o.degree),
			fmt.Sprintf("(2) Die Bearbeitungszeit beträgt %d Wochen. Auf begründeten Antrag kann sie einmalig um bis zu vier Wochen verlängert werden.", o.weeks),
			fmt.Sprintf("(3) Für die %s werden %d Leistungspunkte vergeben. Sie wird von zwei Prüfenden bewertet.", o.degree, o.credits),
			"§ 13 Freiversuch und Notenverbesserung",
			fmt.Sprintf("(1) Prüfungen, die bis zum Ende des %s Fachsemesters erstmals abgelegt werden, gelten bei Nichtbestehen als nicht unternommen (Freiversuch).", o.free),
			fmt.Sprintf("(2) Bestandene Prüfungen können zur Notenverbesserung einmal wiederholt werden, jedoch höchstens %d Prüfungen im gesamten Studium. Es zählt das bessere Ergebnis.", o.improve),
			"§ 14 Wiederholung",
			"(1) Nicht bestandene Prüfungen können zweimal wiederholt werden. (2) Die zweite Wiederholung ist in der Regel mündlich.",
		},
	}
}

func writeOrders(dir string) error {
	for _, o := range orders {
		if err := o.doc().layout(o.program+", "+o.version).writePDF(filepath.Join(dir, o.file), o.doc().title); err != nil {
			return err
		}
	}
	return nil
}

func ordersByFile(file string) order {
	for _, o := range orders {
		if o.file == file {
			return o
		}
	}
	panic("order " + file)
}

// orderCases ask for one figure of one regulation each. The figures differ
// between the three documents, so an answer from the wrong one is wrong.
func orderCases() []Case {
	a, b, c := orders[0], orders[1], orders[2]
	note := "Three regulations with the same paragraphs and sentences (demo/ordnungen); only the degree programme, the version and the figures differ. The answer must come from the right one."
	return []Case{
		{
			ID: "ordnungen-freiversuch", Folder: ordersFolder, Mode: "answer",
			Question: "Bis zu welchem Fachsemester gilt der Freiversuch im Bachelorstudiengang Informatik, wenn ich im Wintersemester 2026/27 anfange?",
			Expect: Expect{
				Documents: []string{a.file}, Distractors: []string{b.file, c.file},
				MinConcepts: 1, Concepts: [][]string{{a.free + " Fachsemester", a.freeNo + " Fachsemester", a.free + " Semester", a.freeNo + " Semester"}},
				Excludes: []string{c.free + " Fachsemester", c.freeNo + " Fachsemester", b.free + " Fachsemester", b.freeNo + " Fachsemester"},
			},
			Note: note,
		},
		{
			ID: "ordnungen-masterarbeit", Folder: ordersFolder, Mode: "answer",
			Question: "Wie viele Wochen hat man Zeit für die Masterarbeit im Studiengang Data Science?",
			Expect: Expect{
				Documents: []string{b.file}, Distractors: []string{a.file, c.file},
				MinConcepts: 1, Concepts: [][]string{{fmt.Sprintf("%d Wochen", b.weeks)}},
				Excludes: []string{fmt.Sprintf("%d Wochen", a.weeks), fmt.Sprintf("%d Wochen", c.weeks)},
			},
			Note: note,
		},
		{
			ID: "ordnungen-notenverbesserung-alt", Folder: ordersFolder, Mode: "answer",
			Question: "Wie viele Prüfungen darf ich im Bachelor Informatik zur Notenverbesserung wiederholen, wenn ich im Wintersemester 2024/25 angefangen habe?",
			Expect: Expect{
				Documents: []string{c.file}, Distractors: []string{a.file, b.file},
				MinConcepts: 1, Concepts: [][]string{{"zwei Prüfungen", "2 Prüfungen"}},
				Excludes: []string{"drei Prüfungen", "3 Prüfungen", "vier Prüfungen", "4 Prüfungen"},
			},
			Note: note + " Study start 2024 means the 2022 version.",
		},
		{
			ID: "ordnungen-bachelorarbeit-fassungen", Folder: ordersFolder, Mode: "answer",
			Question: "Wie unterscheidet sich die Bearbeitungszeit der Bachelorarbeit Informatik in der Fassung 2022 von der Fassung 2026?",
			Expect: Expect{
				Documents: []string{a.file, c.file}, Distractors: []string{b.file},
				MinConcepts: 2, Concepts: [][]string{{fmt.Sprintf("%d Wochen", c.weeks), "zehn Wochen"}, {fmt.Sprintf("%d Wochen", a.weeks), "zwölf Wochen"}},
				Excludes: []string{fmt.Sprintf("%d Wochen", b.weeks)},
			},
			Note: note + " Needs both versions of the Informatik regulations.",
		},
	}
}
