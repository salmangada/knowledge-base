package graph

import (
	"slices"
	"strings"
	"testing"
)

// Pairs that are easy to confuse, per kind: "a | b".
var differentPairs = map[Kind]string{
	KindOrganization: `
Bank of India | Bank of Baroda
Bank of India | State Bank of India
Bank of India | Reserve Bank of India
Air India | Air Asia
Tata Motors | Tata Steel
Tata Consultancy Services | Tata Communications
Infosys | Infosys BPM
Google | Google DeepMind
Amazon | Amazon Web Services
Acme Labs | Acme Foods
Acme India Foods | Acme China Foods
Delhi University | Delhi Technological University
University of Washington | Washington University
University of York | York University
Indian Institute of Technology Delhi | Indian Institute of Technology Bombay
IIT Delhi | IIT Bombay
IIT Delhi | IIIT Delhi
National Institute of Technology Trichy | National Institute of Technology Warangal
Miami University | University of Miami
Boston University | Boston College
University of California (Berkeley) | University of California (Los Angeles)
Indian Institute of Technology (Delhi) | Indian Institute of Technology (Bombay)
Northwestern University | Northwestern Polytechnical University
Delta Airlines | Delta Electronics
Apollo Hospitals | Apollo Tyres
Mahindra Group | Tech Mahindra
HCL Technologies | HCL Infosystems
General Electric | General Motors
Union Bank | Union Bank of India
Oxford University | Oxford Brookes University
Nova Labs | Nova Lab Supplies
Johnson & Johnson | Johnson Controls
Limited Brands | Brands
Life Insurance Corporation of India | General Insurance Corporation of India
Cambridge University | Cambridge University Press
Ernst & Young | Young & Co
Group One | Group Two
Company A | Company B
Solutions Inc | Solutions Plus
First National Bank | First National Bank of Omaha
Western Union | Western Digital
Zoho | Zoho Schools`,
	KindTopic: `
C | C++
C | C#
C++ | C#
Java | JavaScript
Java | Java EE
.NET | .NET Core
Go | Golf
R | Ruby
React | React Native
Angular | AngularJS Material
SQL | NoSQL
SQL | MySQL
SQL | PostgreSQL
SQL Server | SQL
AWS | AWS Lambda
Azure | Azure DevOps
Spring | Spring Boot
Spark | Spark Streaming
TypeScript | JavaScript
Docker | Docker Compose
Git | GitHub
GitHub | GitLab
Machine learning | Deep learning
Supervised learning | Unsupervised learning
Attention | Self-attention
BERT | RoBERTa
GPT-2 | GPT-3
Python 2 | Python 3
Objective-C | C
F# | F
Selenium | Selenium Grid
HTML | HTML5 Canvas
Vue | Vuex
Redux | Redux Saga
Kafka | Kafka Streams
Linux | Linux kernel
REST | Rest Assured
Excel | Excel VBA
Hadoop | HBase
TensorFlow | TensorFlow Lite`,
	KindPlace: `
New York | York
Washington | Washington DC
Delhi | New Delhi Hills
Hyderabad | Secunderabad
San Jose | San Juan
Paris | Paris Texas
London | New London
Georgia | Georgetown`,
	KindWork: `
Attention Is All You Need | Attention Is Not All You Need
AWS Solutions Architect Associate | AWS Solutions Architect Professional
Oracle Certified Associate | Oracle Certified Professional
A Survey of Transformers | A Survey of Vision Transformers
Azure Fundamentals | Azure AI Fundamentals
Scrum Master I | Scrum Master II
Deep Learning Part 1 | Deep Learning Part 2`,
	KindProduct: `
iPhone 14 | iPhone 15
Galaxy S23 | Galaxy S23 Ultra
Photoshop | Photoshop Elements
Model S | Model X
Windows 10 | Windows 11
Disney | Disney+
Notepad | Notepad++`,
}

var samePairs = map[Kind]string{
	KindOrganization: `
Acme Pvt. Ltd. | ACME
Acme Private Limited | Acme Pvt Ltd
Globex Corporation | Globex Corp.
Initech, Inc. | Initech
Hooli LLC | HOOLI
Umbrella GmbH | Umbrella
Contoso Technologies Pvt Ltd | Contoso Technologies
Nova Labs Inc | Nova Labs
Hooli (Previously Initech) | Hooli
Hooli (Previously Initech) | Initech
Johnson and Johnson | Johnson & Johnson
Stark Industries India Private Limited | Stark Industries
The University of Somewhere | University of Somewhere`,
	KindTopic: `
K8s | Kubernetes
JS | JavaScript
Node.js | NodeJS
Node JS | Node.js
REST API | REST APIs
Machine Learning | machine-learning
Golang | Go
Postgres | PostgreSQL
Vue.js | VueJS`,
	KindWork: `
Attention Is All You Need | Attention is all you need.
AWS Certified Solutions Architect – Associate | AWS Certified Solutions Architect - Associate`,
}

func pairsOf(t *testing.T, text string) (out [][2]string) {
	for line := range strings.Lines(strings.TrimSpace(text)) {
		a, b, ok := strings.Cut(strings.TrimSpace(line), " | ")
		if !ok {
			t.Fatalf("bad line %q", line)
		}
		out = append(out, [2]string{a, b})
	}
	return out
}

func sameByName(kind Kind, a, b string) bool {
	typ := EntityType{Kind: kind}
	if resume, _ := TemplateByID("resume"); kind == KindTopic {
		typ = resume.Schema.EntityTypes["skill"]
	}
	na, nb := typ.nameForms(a).Names, typ.nameForms(b).Names
	return slices.ContainsFunc(na, func(n string) bool { return slices.Contains(nb, n) })
}

// The target is at most 1 wrong merge in 100.
func TestNames_WrongMerges(t *testing.T) {
	total, wrong := 0, 0
	for kind, text := range differentPairs {
		for _, p := range pairsOf(t, text) {
			total++
			if sameByName(kind, p[0], p[1]) {
				wrong++
				t.Logf("%s: %q and %q are joined", kind, p[0], p[1])
			}
		}
	}
	t.Logf("%d of %d different pairs joined", wrong, total)
	if wrong*100 > total {
		t.Errorf("more than 1%% wrong")
	}
}

// What the names miss goes to the model, so this needs no perfect score.
func TestNames_FoundMerges(t *testing.T) {
	total, found := 0, 0
	for kind, text := range samePairs {
		for _, p := range pairsOf(t, text) {
			total++
			if sameByName(kind, p[0], p[1]) {
				found++
			} else {
				t.Logf("%s: %q and %q are left to the model", kind, p[0], p[1])
			}
		}
	}
	t.Logf("%d of %d same pairs joined", found, total)
	if found*100 < total*85 {
		t.Errorf("fewer than 85%% found")
	}
}

func TestKeyAgrees(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		a, b string
		want bool
	}{
		{KindPerson, "Asha Rao", "ASHA R. RAO", true},
		{KindPerson, "Asha Rao", "Ben Cole", false},
		{KindOrganization, "Acme Foods", "Acme Labs", false},
		{KindOrganization, "Acme", "Globex", false},
		{KindWork, "Any title", "Another", true},
	} {
		if got := keyAgrees(tc.kind, tc.a, tc.b); got != tc.want {
			t.Errorf("%q and %q: got %v", tc.a, tc.b, got)
		}
	}
}
