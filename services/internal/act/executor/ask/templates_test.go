package ask

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestReviewRequestTemplatesRender(t *testing.T) {
	subject, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/templates/email-subject.txt")
	if err != nil {
		t.Fatal(err)
	}
	body, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/templates/email-body.txt")
	if err != nil {
		t.Fatal(err)
	}
	s, b, err := parseTemplates("email", store.Channel{Subject: strings.TrimSpace(string(subject)), Body: string(body)})
	if err != nil {
		t.Fatal(err)
	}
	links := AnswerLinks{AnswerURL: "https://api.example/answer?token=t", OptOutURL: "https://api.example/answer?token=t&stop=1"}
	a := store.Action{ActionID: "a1", Subject: "o1", Field: "review_score"}
	gotSubject, _ := renderAsk(s, a, links)
	gotBody, err := renderAsk(b, a, links)
	if err != nil || gotSubject != "How was your order o1?" || !strings.Contains(gotBody, "here: https://api.example/answer?token=t\n") {
		t.Fatalf("subject %q body %q err %v", gotSubject, gotBody, err)
	}
}
