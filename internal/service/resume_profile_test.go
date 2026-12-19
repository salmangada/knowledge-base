package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

func sampleProfile() *models.ResumeProfile {
	return &models.ResumeProfile{
		DocumentID:    "resume",
		CandidateName: "Jane Doe",
		Email:         "jane@example.com",
		Summary:       "Backend engineer.",
		Skills:        `["Go", " AWS ", ""]`,
		Experience: `[{"company":"Northwind Cloud (Previously Blue Harbor)","role":"Software Engineer","duration":"September 2022 - Present","description":"` + strings.Repeat("Built Go services. ", 40) + `"},
		              {"company":"Tailspin Labs, Bangalore","role":"Software Engineer Intern","duration":"March 2022 - Aug 2022","description":""}]`,
		Education:      `[{"institution":"State University","degree":"MCA","year":"2022"}]`,
		Certifications: `["AWS Developer Associate"]`,
	}
}

func TestFormatResumeProfile_IncludesExperienceAndEducation(t *testing.T) {
	got := formatResumeProfile(sampleProfile(), time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
	for _, want := range []string{
		"### Jane Doe | jane@example.com",
		"Summary: Backend engineer.",
		"Experience:\n- Software Engineer at Northwind Cloud (Previously Blue Harbor) (September 2022 - Present) [Sep 2022 – present, 4 yrs 4 mos]: Built Go services.",
		"- Software Engineer Intern at Tailspin Labs, Bangalore (March 2022 - Aug 2022) [Mar 2022 – Aug 2022, 6 mos]\n",
		"Total experience: 4 yrs 10 mos",
		"Education:\n- MCA, State University (2022)",
		"Skills: Go, AWS\n",
		"Certifications: AWS Developer Associate",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("profile block missing %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "Northwind Cloud") > strings.Index(got, "Tailspin Labs") {
		t.Fatal("experience must keep the resume's order")
	}
	if strings.Count(got, "Built Go services.") > profileDescriptionMax/len("Built Go services. ")+1 {
		t.Fatal("long role descriptions must be clipped")
	}
}

func TestFormatResumeProfile_SkipsMissingOrBadFields(t *testing.T) {
	got := formatResumeProfile(&models.ResumeProfile{CandidateName: "Jane Doe", Experience: "not json", Education: "[]", Skills: "null"}, time.Now())
	if got != "### Jane Doe\n" {
		t.Fatalf("want only the name line, got %q", got)
	}
}

type memProfiles struct {
	repository.ResumeProfileRepository
	byDoc map[string]*models.ResumeProfile
}

func (m memProfiles) GetByDocumentID(_ context.Context, id string) (*models.ResumeProfile, error) {
	return m.byDoc[id], nil
}

func TestBuildResumeProfileSummary_OncePerResumeInResultOrder(t *testing.T) {
	second := &models.ResumeProfile{DocumentID: "other", CandidateName: "John Roe"}
	svc := &ChatService{resumeProfileRepo: memProfiles{byDoc: map[string]*models.ResumeProfile{"resume": sampleProfile(), "other": second}}}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{
		{DocumentID: "resume"}, {DocumentID: "other"}, {DocumentID: "resume"}, {DocumentID: "no-profile"},
	}}
	got := svc.buildResumeProfileSummary(context.Background(), pCtx)
	if strings.Count(got, "### Jane Doe") != 1 || !strings.Contains(got, "### John Roe") {
		t.Fatalf("each resume's profile must appear once:\n%s", got)
	}
	if strings.Index(got, "Jane Doe") > strings.Index(got, "John Roe") {
		t.Fatal("profiles must follow result order")
	}
}
