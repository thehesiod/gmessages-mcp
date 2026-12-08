package gm

import (
	"slices"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func TestFilterFolder(t *testing.T) {
	statuses := map[string]gmproto.ConversationStatus{
		"unknown":  gmproto.ConversationStatus_UNKNOWN_CONVERSATION_STATUS,
		"active":   gmproto.ConversationStatus_ACTIVE,
		"archived": gmproto.ConversationStatus_ARCHIVED,
		"kept":     gmproto.ConversationStatus_KEEP_ARCHIVED,
		"spam":     gmproto.ConversationStatus_SPAM_FOLDER,
		"blocked":  gmproto.ConversationStatus_BLOCKED_FOLDER,
		"deleted":  gmproto.ConversationStatus_DELETED,
	}
	ids := func(archived bool) []string {
		var convs []*gmproto.Conversation
		for id, status := range statuses {
			convs = append(convs, &gmproto.Conversation{ConversationID: id, Status: status})
		}
		var out []string
		for _, c := range filterFolder(convs, archived) {
			out = append(out, c.GetConversationID())
		}
		slices.Sort(out)

		return out
	}
	if got := ids(false); !slices.Equal(got, []string{"active", "unknown"}) {
		t.Fatalf("inbox = %v", got)
	}
	if got := ids(true); !slices.Equal(got, []string{"archived", "kept", "unknown"}) {
		t.Fatalf("archive = %v", got)
	}
}
