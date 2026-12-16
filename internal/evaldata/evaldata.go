// Package evaldata embeds the golden retrieval dataset used by the evaluation
// harness. Evidence strings mark a chunk as relevant when any of them appear
// in the retrieved content.
package evaldata

import (
	_ "embed"
	"encoding/json"
)

//go:embed golden.json
var goldenJSON []byte

type EvalQuery struct {
	Query            string     `json:"query"`
	KnowledgeBaseIDs []string   `json:"knowledge_base_ids,omitempty"`
	Evidence         StringList `json:"evidence"`
}

// StringList accepts either a JSON string or an array of strings, so the
// hand-edited golden dataset stays forgiving to write.
type StringList []string

func (s *StringList) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*s = []string{single}
		return nil
	}

	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*s = list
	return nil
}

type Dataset struct {
	DefaultKBIDs []string    `json:"default_kb_ids"`
	Queries      []EvalQuery `json:"queries"`
}

func Load() (Dataset, error) {
	var dataset Dataset
	if err := json.Unmarshal(goldenJSON, &dataset); err != nil {
		return dataset, err
	}
	return dataset, nil
}
