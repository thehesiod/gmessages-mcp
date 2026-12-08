package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

type participantOut struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Number string `json:"number,omitempty"`
	IsMe   bool   `json:"is_me,omitempty"`
}

type conversationOut struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	IsGroup      bool             `json:"is_group,omitempty"`
	Type         string           `json:"type"`
	Unread       bool             `json:"unread,omitempty"`
	LastMessage  string           `json:"last_message,omitempty"`
	LastActivity string           `json:"last_activity,omitempty"`
	Participants []participantOut `json:"participants,omitempty"`
}

type messageOut struct {
	ID      string   `json:"id"`
	Time    string   `json:"time"`
	From    string   `json:"from"`
	FromMe  bool     `json:"from_me,omitempty"`
	Text    string   `json:"text,omitempty"`
	Media   []string `json:"media,omitempty"`
	Status  string   `json:"status,omitempty"`
	ReplyTo string   `json:"reply_to,omitempty"`
}

func microsToTime(us int64) string {
	if us == 0 {
		return ""
	}

	return time.UnixMicro(us).Local().Format(time.RFC3339)
}

func convOut(c *gmproto.Conversation) conversationOut {
	out := conversationOut{
		ID:           c.GetConversationID(),
		Name:         c.GetName(),
		IsGroup:      c.GetIsGroupChat(),
		Type:         strings.TrimPrefix(c.GetType().String(), "ConversationType_"),
		Unread:       c.GetUnread(),
		LastActivity: microsToTime(c.GetLastMessageTimestamp()),
	}
	if lm := c.GetLatestMessage(); lm != nil {
		out.LastMessage = lm.GetDisplayContent()
	}
	for _, p := range c.GetParticipants() {
		out.Participants = append(out.Participants, participantOut{
			ID:     p.GetID().GetParticipantID(),
			Name:   p.GetFullName(),
			Number: p.GetFormattedNumber(),
			IsMe:   p.GetIsMe(),
		})
	}

	return out
}

func msgOut(m *gmproto.Message, names map[string]string, me map[string]bool) messageOut {
	pid := m.GetParticipantID()
	from := names[pid]
	if from == "" {
		from = pid
	}
	out := messageOut{
		ID:     m.GetMessageID(),
		Time:   microsToTime(m.GetTimestamp()),
		From:   from,
		FromMe: me[pid],
		Status: strings.TrimPrefix(m.GetMessageStatus().GetStatus().String(), "MessageStatusType_"),
	}
	if r := m.GetReplyMessage(); r != nil {
		out.ReplyTo = r.GetMessageID()
	}
	var text []string
	for _, info := range m.GetMessageInfo() {
		if mc := info.GetMessageContent(); mc != nil {
			text = append(text, mc.GetContent())
		}
		if media := info.GetMediaContent(); media != nil {
			out.Media = append(out.Media, fmt.Sprintf("%s (%s, %d bytes)", media.GetMediaName(), media.GetMimeType(), media.GetSize()))
		}
	}
	out.Text = strings.Join(text, "\n")

	return out
}

type listConversationsArgs struct {
	Limit    int  `json:"limit"`
	Archived bool `json:"archived"`
}

type listMessagesArgs struct {
	ConversationID string `json:"conversation_id"`
	Limit          int    `json:"limit"`
	BeforeID       string `json:"before_id"`
	BeforeTime     int64  `json:"before_timestamp_us"`
}

type sendMessageArgs struct {
	ConversationID string `json:"conversation_id"`
	PhoneNumber    string `json:"phone_number"`
	Text           string `json:"text"`
}

func (s *Server) registerMessageTools() {
	s.mcp.AddTool(mcp.NewTool("list_conversations",
		mcp.WithDescription("List Google Messages conversations (SMS/MMS/RCS), most recent first, with participants and the latest message preview."),
		mcp.WithNumber("limit", mcp.Description("max conversations (default 25, max 100)")),
		mcp.WithBoolean("archived", mcp.Description("list the archive folder instead of the inbox")),
		mcp.WithReadOnlyHintAnnotation(true),
	), mcp.NewTypedToolHandler(func(ctx context.Context, _ mcp.CallToolRequest, a listConversationsArgs) (*mcp.CallToolResult, error) {
		limit := a.Limit
		if limit <= 0 {
			limit = 25
		}
		convs, err := s.msgs.ListConversations(ctx, min(limit, 100), a.Archived)
		if err != nil {
			return errResult(err)
		}
		out := make([]conversationOut, 0, len(convs))
		for _, c := range convs {
			out = append(out, convOut(c))
		}

		return jsonResult(out)
	}))

	s.mcp.AddTool(mcp.NewTool("list_messages",
		mcp.WithDescription("Fetch messages in a conversation, newest first. For older pages pass next_before_id/next_before_timestamp_us from the previous result. Does not mark anything read."),
		mcp.WithString("conversation_id", mcp.Required(), mcp.Description("id from list_conversations")),
		mcp.WithNumber("limit", mcp.Description("max messages (default 30, max 100)")),
		mcp.WithString("before_id", mcp.Description("paging cursor: next_before_id from the previous page")),
		mcp.WithNumber("before_timestamp_us", mcp.Description("paging cursor: next_before_timestamp_us from the previous page")),
		mcp.WithReadOnlyHintAnnotation(true),
	), mcp.NewTypedToolHandler(func(ctx context.Context, _ mcp.CallToolRequest, a listMessagesArgs) (*mcp.CallToolResult, error) {
		limit := a.Limit
		if limit <= 0 {
			limit = 30
		}
		var cursor *gmproto.Cursor
		if a.BeforeID != "" {
			cursor = &gmproto.Cursor{LastItemID: a.BeforeID, LastItemTimestamp: a.BeforeTime}
		}
		conv, err := s.msgs.GetConversation(ctx, a.ConversationID)
		if err != nil {
			return errResult(fmt.Errorf("get conversation: %w", err))
		}
		names, me := map[string]string{}, map[string]bool{}
		for _, p := range conv.GetParticipants() {
			id := p.GetID().GetParticipantID()
			names[id] = p.GetFullName()
			if names[id] == "" {
				names[id] = p.GetFormattedNumber()
			}
			me[id] = p.GetIsMe()
		}
		resp, err := s.msgs.FetchMessages(ctx, a.ConversationID, min(limit, 100), cursor)
		if err != nil {
			return errResult(err)
		}
		msgs := make([]messageOut, 0, len(resp.GetMessages()))
		for _, m := range resp.GetMessages() {
			msgs = append(msgs, msgOut(m, names, me))
		}
		out := map[string]any{"conversation": convOut(conv), "messages": msgs}
		if c := resp.GetCursor(); c != nil && len(msgs) > 0 {
			out["next_before_id"] = c.GetLastItemID()
			out["next_before_timestamp_us"] = c.GetLastItemTimestamp()
		}

		return jsonResult(out)
	}))

	s.mcp.AddTool(mcp.NewTool("send_message",
		mcp.WithDescription("Send a text (SMS/RCS) from the user's phone number. Give conversation_id, or phone_number (E.164, e.g. +14085551234) to open/create a 1:1 conversation. This reaches a real person: only send text the user approved verbatim."),
		mcp.WithString("conversation_id", mcp.Description("existing conversation id")),
		mcp.WithString("phone_number", mcp.Description("E.164 recipient number when no conversation_id")),
		mcp.WithString("text", mcp.Required(), mcp.Description("message text")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithOpenWorldHintAnnotation(true),
	), mcp.NewTypedToolHandler(func(ctx context.Context, _ mcp.CallToolRequest, a sendMessageArgs) (*mcp.CallToolResult, error) {
		if strings.TrimSpace(a.Text) == "" {
			return errResult(fmt.Errorf("text is empty"))
		}
		convID := a.ConversationID
		if convID == "" {
			if a.PhoneNumber == "" {
				return errResult(fmt.Errorf("give conversation_id or phone_number"))
			}
			id, err := s.msgs.ConversationForNumber(ctx, a.PhoneNumber)
			if err != nil {
				return errResult(err)
			}
			convID = id
		}
		if _, err := s.msgs.SendText(ctx, convID, a.Text); err != nil {
			return errResult(err)
		}

		return mcp.NewToolResultText(fmt.Sprintf("Sent to conversation %s.", convID)), nil
	}))
}
