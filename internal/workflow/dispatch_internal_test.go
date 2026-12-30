package workflow

import (
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	enumspb "go.temporal.io/api/enums/v1"
)

func TestImplementOptions_AC4_implementはIDで二重起動を防ぎdispatchが終わっても動きmemoにissueを持つ(t *testing.T) {
	options := implementOptions(port.TicketRef{ID: "3001", Repository: "o/app", Number: 7})

	if options.WorkflowID != "implement-3001" || options.ParentClosePolicy != enumspb.PARENT_CLOSE_POLICY_ABANDON || options.Memo[ImplementMemoIssue] != "o/app#7" {
		t.Fatalf("options = %+v, want implement-3001, abandoned, and memo issue o/app#7", options)
	}
}
