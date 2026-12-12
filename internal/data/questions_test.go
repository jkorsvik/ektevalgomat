package data

import (
	"bytes"
	"testing"
)

func TestQuestionsIndexIsLoadedAndHasProvenance(t *testing.T) {
	idx := QuestionsSummary()
	if idx.Source.Name == "" || idx.Source.API == "" || idx.Source.HumanURL == "" || idx.Source.RetrievedAt == "" {
		t.Errorf("incomplete provenance: %+v", idx.Source)
	}
	if idx.Source.Session != "2026-2027" {
		t.Errorf("session = %q, want 2026-2027", idx.Source.Session)
	}
	if len(idx.Questions) == 0 {
		t.Fatal("QuestionsSummary().Questions is empty")
	}
	if idx.Counts.Questions != len(idx.Questions) {
		t.Errorf("counts.questions = %d, len(questions) = %d", idx.Counts.Questions, len(idx.Questions))
	}
	for _, q := range idx.Questions {
		if q.ID == "" || q.Number <= 0 || q.Date == "" || q.PersonID == "" || q.PersonName == "" || q.Title == "" || q.URL == "" {
			t.Errorf("incomplete question record: %+v", q)
			break
		}
	}
}

func TestQuestionsIndexNeverStoresFoedselsdatoOrPrivateFields(t *testing.T) {
	lower := bytes.ToLower(questionsIndexJSON)
	for _, forbidden := range [][]byte{
		[]byte("foedselsdato"),
		[]byte("doedsdato"),
		[]byte("personnummer"),
		[]byte("fodselsnummer"),
		[]byte("privat_adresse"),
	} {
		if bytes.Contains(lower, forbidden) {
			t.Fatalf("embedded questions/index.json contains forbidden key %q", forbidden)
		}
	}
}

func TestQuestionsCountByPartyUsesCanonicalIDs(t *testing.T) {
	counts := QuestionsCountByParty()
	if len(counts) == 0 {
		t.Fatal("QuestionsCountByParty() is empty")
	}
	if _, bad := counts["r"]; bad {
		t.Fatal(`non-canonical "r" found in QuestionsCountByParty()`)
	}
	if counts["rodt"] == 0 {
		t.Error("expected rodt to have written questions in 2026-2027")
	}
	total := 0
	for id, n := range counts {
		if n <= 0 {
			t.Errorf("party %s has non-positive count %d", id, n)
		}
		if id != "pf" && id != "uav" {
			if _, ok := Store.Party(id); !ok {
				t.Errorf("party id %q is not canonical in Store.Party", id)
			}
		}
		total += n
	}
	if total != len(QuestionsSummary().Questions) {
		t.Errorf("party counts sum to %d, total questions = %d", total, len(QuestionsSummary().Questions))
	}
	// Mutating returned map must not affect subsequent calls.
	counts["rodt"] = -999
	if QuestionsCountByParty()["rodt"] <= 0 {
		t.Fatal("QuestionsCountByParty() leaked internal mutable map")
	}
}

func TestQuestionsForPersonFiltersAndSortsNewestFirst(t *testing.T) {
	idx := QuestionsSummary()
	var samplePerson string
	counts := map[string]int{}
	for _, q := range idx.Questions {
		counts[q.PersonID]++
		if counts[q.PersonID] >= 3 && samplePerson == "" {
			samplePerson = q.PersonID
		}
	}
	if samplePerson == "" {
		t.Fatal("expected at least one MP with >= 3 written questions")
	}

	got := QuestionsForPerson(samplePerson)
	if len(got) != counts[samplePerson] {
		t.Fatalf("QuestionsForPerson(%s) returned %d questions, want %d", samplePerson, len(got), counts[samplePerson])
	}
	for i, q := range got {
		if q.PersonID != samplePerson {
			t.Errorf("got[%d].PersonID = %q, want %q", i, q.PersonID, samplePerson)
		}
		if i > 0 {
			prev := got[i-1]
			if prev.Date < q.Date {
				t.Errorf("not sorted newest first at %d: %s before %s", i, prev.Date, q.Date)
			}
			if prev.Date == q.Date && prev.Number < q.Number {
				t.Errorf("same-date tie not sorted descending by number at %d: %d before %d", i, prev.Number, q.Number)
			}
		}
	}

	if none := QuestionsForPerson("NOBODY"); len(none) != 0 {
		t.Errorf("unknown person returned %d questions", len(none))
	}
}
