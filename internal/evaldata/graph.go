package evaldata

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed graph/*.yaml
var graphFS embed.FS

// GraphSet is a list of made-up documents for one section template, with the
// connections a careful reader would write down.
type GraphSet struct {
	Template  string     `yaml:"template"`
	Documents []GraphDoc `yaml:"documents"`
}

// GraphDoc is one document. Facts must be found; Optional ones are right but
// not counted when missing.
type GraphDoc struct {
	ID       string   `yaml:"id"`
	Title    string   `yaml:"title"`
	Text     string   `yaml:"text"`
	Facts    []string `yaml:"facts"`
	Optional []string `yaml:"optional"`
}

// GraphFact is a parsed "from | connection | to | dates" line.
type GraphFact struct{ From, Type, To, Dates string }

// ParseGraphFact reads one line of Facts or Optional.
func ParseGraphFact(line string) (GraphFact, error) {
	parts := strings.Split(line, "|")
	if len(parts) < 3 || len(parts) > 4 {
		return GraphFact{}, fmt.Errorf("graph fact %q: want from | connection | to | dates", line)
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	f := GraphFact{From: parts[0], Type: parts[1], To: parts[2]}
	if len(parts) == 4 {
		f.Dates = parts[3]
	}
	return f, nil
}

// LoadGraph returns every set of the graph accuracy test.
func LoadGraph() ([]GraphSet, error) {
	paths, err := fs.Glob(graphFS, "graph/*.yaml")
	if err != nil {
		return nil, err
	}
	var out []GraphSet
	for _, path := range paths {
		data, err := graphFS.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var set GraphSet
		if err := yaml.Unmarshal(data, &set); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, set)
	}
	return out, nil
}

//go:embed questions.yaml
var questionsYAML []byte

// QuestionSet is a list of questions to a section, each with the search form
// it should become.
type QuestionSet struct {
	Template  string      `yaml:"template"`
	Questions [][2]string `yaml:"questions"`
}

// LoadQuestions returns the questions of the search test.
func LoadQuestions() ([]QuestionSet, error) {
	var out []QuestionSet
	err := yaml.Unmarshal(questionsYAML, &out)
	return out, err
}
