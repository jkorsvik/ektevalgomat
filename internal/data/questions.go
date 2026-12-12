package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
)

// Written parliamentary questions for the current session, built by
// tools/analytics/build_questions_index.py from data.stortinget.no.
//
// Boundary: only public parliamentary fields (question id, number, date,
// questioner id/name/party, minister title, title, status, URL) are stored.
// Personal fields such as foedselsdato are stripped at build time.
//
//go:embed questions/index.json
var questionsIndexJSON []byte

// WrittenQuestion is one written question from a representative to a minister.
type WrittenQuestion struct {
	ID              string `json:"id"`
	Number          int    `json:"number"`
	Date            string `json:"date"`
	PersonID        string `json:"person_id"`
	PersonName      string `json:"person_name"`
	PartyID         string `json:"party_id"`
	PartyName       string `json:"party_name"`
	ToMinisterTitle string `json:"to_minister_title"`
	Title           string `json:"title"`
	Status          int    `json:"status"`
	URL             string `json:"url"`
}

// QuestionsSource describes the provenance of the written questions index.
type QuestionsSource struct {
	Name        string `json:"name"`
	API         string `json:"api"`
	HumanURL    string `json:"human_url"`
	Session     string `json:"session"`
	RetrievedAt string `json:"retrieved_at"`
	Note        string `json:"note"`
}

// QuestionsCounts summarizes the embedded question index.
type QuestionsCounts struct {
	Questions int            `json:"questions"`
	People    int            `json:"people"`
	ByParty   map[string]int `json:"by_party"`
}

// QuestionsIndex is the complete embedded written questions artefact.
type QuestionsIndex struct {
	Source    QuestionsSource   `json:"source"`
	Counts    QuestionsCounts   `json:"counts"`
	Questions []WrittenQuestion `json:"questions"`
}

var questionsIndexDoc = mustLoadQuestions()

func mustLoadQuestions() QuestionsIndex {
	var idx QuestionsIndex
	if err := json.Unmarshal(questionsIndexJSON, &idx); err != nil {
		panic(fmt.Sprintf("internal/data/questions/index.json is not valid: %v", err))
	}
	if len(idx.Questions) == 0 {
		panic("internal/data/questions/index.json holds no questions; run tools/analytics/build_questions_index.py")
	}
	if idx.Source.RetrievedAt == "" || idx.Source.Session == "" || idx.Source.API == "" {
		panic("internal/data/questions/index.json has incomplete provenance")
	}
	return idx
}

// QuestionsSummary returns a defensive copy of the written questions index.
func QuestionsSummary() QuestionsIndex {
	out := QuestionsIndex{
		Source:    questionsIndexDoc.Source,
		Counts:    questionsIndexDoc.Counts,
		Questions: append([]WrittenQuestion(nil), questionsIndexDoc.Questions...),
	}
	if questionsIndexDoc.Counts.ByParty != nil {
		out.Counts.ByParty = make(map[string]int, len(questionsIndexDoc.Counts.ByParty))
		for k, v := range questionsIndexDoc.Counts.ByParty {
			out.Counts.ByParty[k] = v
		}
	}
	return out
}

// QuestionsForPerson returns all written questions asked by the given person ID,
// sorted newest first (Date descending, then Number descending, then ID descending).
func QuestionsForPerson(personID string) []WrittenQuestion {
	if personID == "" {
		return nil
	}
	var out []WrittenQuestion
	for _, q := range questionsIndexDoc.Questions {
		if q.PersonID == personID {
			out = append(out, q)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date > out[j].Date
		}
		if out[i].Number != out[j].Number {
			return out[i].Number > out[j].Number
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// QuestionsCountByParty derives per-party question counts directly from the
// embedded question records.
func QuestionsCountByParty() map[string]int {
	counts := map[string]int{}
	for _, q := range questionsIndexDoc.Questions {
		if q.PartyID == "" {
			continue
		}
		counts[q.PartyID]++
	}
	return counts
}
