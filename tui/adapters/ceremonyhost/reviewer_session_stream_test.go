package ceremonyhost

import (
	"context"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #291: given the session's request path, the reviewer takes it,
// never its own stream.
func TestReviewerTakesTheSessionsRequestPath(t *testing.T) {
	own := &scriptedModel{}
	session := &scriptedModel{replies: []string{`{"accepted":true,"findings":[]}`}}
	verdict, err := (Reviewer{Models: own}).Review(context.Background(), application.ReviewRequest{SessionModel: "session/model", Draft: "# draft", Stream: session})
	if err != nil || !verdict.Accepted || len(session.requests) != 1 || len(own.requests) != 0 {
		t.Fatalf("%+v %v own %d session %d", verdict, err, len(own.requests), len(session.requests))
	}
}
