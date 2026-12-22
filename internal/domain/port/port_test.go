package port

import "testing"

func TestPullRequestState_AC2_NewPullRequestStateはghの状態だけを受け付ける(t *testing.T) {
	for _, value := range []string{"OPEN", "MERGED", "CLOSED"} {
		if got, err := NewPullRequestState(value); err != nil || string(got) != value {
			t.Errorf("NewPullRequestState(%q) = %q, %v", value, got, err)
		}
	}

	_, err := NewPullRequestState("DRAFT")

	if err == nil {
		t.Fatal("NewPullRequestState accepted DRAFT")
	}
}

func TestQueueResult_AC2_NewQueueResultは既知の結果だけを受け付ける(t *testing.T) {
	for _, result := range []QueueResult{QueueResultQueued, QueueResultRejected, QueueResultDeferred} {
		if got, err := NewQueueResult(string(result)); err != nil || got != result {
			t.Errorf("NewQueueResult(%q) = %q, %v", result, got, err)
		}
	}

	_, err := NewQueueResult("waiting")

	if err == nil {
		t.Fatal("NewQueueResult accepted an unknown result")
	}
}

func TestTicketRef_AC2_NewTicketRefは形の正しい参照だけを受け付ける(t *testing.T) {
	got, err := NewTicketRef("3912345678", "hgsg11/paracell-factory", 2)

	if err != nil || got != (TicketRef{ID: "3912345678", Repository: "hgsg11/paracell-factory", Number: 2}) {
		t.Fatalf("NewTicketRef = %+v, %v", got, err)
	}
}

func TestTicketRef_AC2_NewTicketRefは空のID形の悪いリポジトリ正でない番号を拒否する(t *testing.T) {
	cases := map[string]struct {
		id         string
		repository string
		number     int
	}{
		"空のID":       {"", "o/r", 1},
		"空白だけのID":    {"  ", "o/r", 1},
		"前後に空白のあるID": {" 1 ", "o/r", 1},
		"空のリポジトリ":    {"1", "", 1},
		"ownerだけ":    {"1", "o", 1},
		"ownerがない":   {"1", "/r", 1},
		"repoがない":    {"1", "o/", 1},
		"区切りが多い":     {"1", "o/r/x", 1},
		"空白を含むリポジトリ": {"1", "o /r", 1},
		"番号が0":       {"1", "o/r", 0},
		"番号が負":       {"1", "o/r", -3},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := NewTicketRef(tc.id, tc.repository, tc.number); err == nil {
				t.Fatalf("NewTicketRef(%q, %q, %d) = %+v, want an error", tc.id, tc.repository, tc.number, got)
			}
		})
	}
}
