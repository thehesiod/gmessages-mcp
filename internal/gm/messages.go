// Package gm wraps libgm (the reverse-engineered Google Messages for web client from mautrix-gmessages)
// for SMS/RCS: Google-account pairing, conversation and message listing, and sending.
package gm

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
	"go.mau.fi/util/exhttp"
)

var ErrNotPaired = errors.New("Google Messages is not paired; call pair_messages and confirm the emoji on your phone")

type Client struct {
	auth *libgm.AuthData
	log  zerolog.Logger
	save func()

	mu      sync.Mutex
	cli     *libgm.Client
	status  string
	pairErr error
}

// New creates the wrapper; save persists the session whenever libgm changes it.
func New(auth *libgm.AuthData, log zerolog.Logger, save func()) *Client {
	return &Client{auth: auth, log: log, save: save, status: "not connected"}
}

func (c *Client) Paired() bool {
	return c.auth.Mobile != nil && c.auth.TachyonAuthToken != nil
}

func (c *Client) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pairErr != nil {
		return fmt.Sprintf("%s (last pairing error: %v)", c.status, c.pairErr)
	}

	return c.status
}

func (c *Client) setStatus(s string) {
	c.mu.Lock()
	c.status = s
	c.mu.Unlock()
	c.log.Info().Str("status", s).Msg("messages status")
}

func (c *Client) newLibgm() *libgm.Client {
	cli := libgm.NewClient(c.auth, nil, c.log.With().Str("component", "libgm").Logger(), exhttp.ClientSettings{})
	cli.SetEventHandler(c.handleEvent)

	return cli
}

func (c *Client) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *events.ClientReady:
		c.setStatus("connected")
	case *events.AuthTokenRefreshed:
		go c.save()
	case *events.ListenFatalError:
		c.setStatus(fmt.Sprintf("disconnected (fatal: %v)", evt.Error))
	case *events.ListenTemporaryError:
		c.setStatus(fmt.Sprintf("reconnecting (%v)", evt.Error))
	case *events.ListenRecovered:
		c.setStatus("connected")
	case *events.PhoneNotResponding:
		c.setStatus("connected, but the phone is not responding")
	case *events.PhoneRespondingAgain:
		c.setStatus("connected")
	case *gmproto.RevokePairData, *events.GaiaLoggedOut:
		c.setStatus("unpaired by the phone or Google; call pair_messages again")
	}
}

// Connect starts the long-poll connection for an already-paired session.
func (c *Client) Connect(ctx context.Context) error {
	if !c.Paired() {
		return ErrNotPaired
	}
	c.mu.Lock()
	if c.cli == nil {
		c.cli = c.newLibgm()
	}
	cli := c.cli
	c.mu.Unlock()
	if cli.IsConnected() {
		c.setStatus("connected")
		return nil
	}
	if err := cli.Connect(ctx); err != nil {
		c.setStatus(fmt.Sprintf("connect failed: %v", err))
		return err
	}
	c.setStatus("connected")

	return nil
}

func (c *Client) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cli != nil {
		c.cli.Disconnect()
	}
}

// StartPairing begins Google-account pairing and returns the emoji the user must confirm on the phone.
// Pairing completes in the background (status shows the result) and the session is saved on success.
func (c *Client) StartPairing(ctx, bgCtx context.Context) (string, error) {
	c.Disconnect()
	c.auth.ClearPairing()
	cli := c.newLibgm()
	if err := cli.FetchConfig(ctx); err != nil {
		return "", fmt.Errorf("fetch config (cookies valid?): %w", err)
	}
	emoji, sess, err := cli.StartGaiaPairing(ctx, bgCtx)
	if err != nil {
		cli.Disconnect()
		return "", fmt.Errorf("start pairing: %w", err)
	}
	c.mu.Lock()
	c.cli = cli
	c.pairErr = nil
	c.status = "waiting for emoji confirmation on the phone"
	c.mu.Unlock()

	go func() {
		waitCtx, cancel := context.WithTimeout(bgCtx, 5*time.Minute)
		defer cancel()
		if _, err := cli.FinishGaiaPairing(waitCtx, sess); err != nil {
			cli.Disconnect()
			c.mu.Lock()
			c.pairErr = err
			c.status = "not paired"
			c.mu.Unlock()
			return
		}
		c.save()
		if err := c.Connect(bgCtx); err != nil {
			c.log.Err(err).Msg("connect after pairing")
		}
	}()

	return emoji, nil
}

func (c *Client) ready() (*libgm.Client, error) {
	c.mu.Lock()
	cli := c.cli
	c.mu.Unlock()
	if !c.Paired() || cli == nil {
		return nil, ErrNotPaired
	}
	if !cli.IsConnected() {
		return nil, fmt.Errorf("Google Messages is not connected: %s", c.Status())
	}

	return cli, nil
}

func (c *Client) ListConversations(ctx context.Context, count int, archived bool) ([]*gmproto.Conversation, error) {
	cli, err := c.ready()
	if err != nil {
		return nil, err
	}
	folder := gmproto.ListConversationsRequest_INBOX
	if archived {
		folder = gmproto.ListConversationsRequest_ARCHIVE
	}
	resp, err := cli.ListConversations(ctx, &gmproto.ListConversationsRequest{Count: int64(count), Folder: folder})
	if err != nil {
		return nil, err
	}

	return filterFolder(resp.GetConversations(), archived), nil
}

// filterFolder keeps only conversations whose status belongs in the requested folder: never spam,
// blocked or deleted threads, and archived threads only when the archive was asked for. A thread with
// no status is kept: it is whatever Google's folder query returned.
func filterFolder(convs []*gmproto.Conversation, archived bool) []*gmproto.Conversation {
	kept := convs[:0]
	for _, conv := range convs {
		switch conv.GetStatus() {
		case gmproto.ConversationStatus_SPAM_FOLDER, gmproto.ConversationStatus_BLOCKED_FOLDER,
			gmproto.ConversationStatus_DELETED:
			continue
		case gmproto.ConversationStatus_ARCHIVED, gmproto.ConversationStatus_KEEP_ARCHIVED:
			if !archived {
				continue
			}
		case gmproto.ConversationStatus_ACTIVE:
			if archived {
				continue
			}
		}
		kept = append(kept, conv)
	}

	return kept
}

func (c *Client) GetConversation(ctx context.Context, id string) (*gmproto.Conversation, error) {
	cli, err := c.ready()
	if err != nil {
		return nil, err
	}

	return cli.GetConversation(ctx, id)
}

// FetchMessages returns up to count messages, newest first; pass the previous page's cursor to go back.
func (c *Client) FetchMessages(ctx context.Context, convID string, count int, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	cli, err := c.ready()
	if err != nil {
		return nil, err
	}

	return cli.FetchMessages(ctx, convID, int64(count), cursor)
}

// ConversationForNumber gets or creates the 1:1 conversation with an E.164 phone number.
func (c *Client) ConversationForNumber(ctx context.Context, phone string) (string, error) {
	cli, err := c.ready()
	if err != nil {
		return "", err
	}
	resp, err := cli.GetOrCreateConversation(ctx, &gmproto.GetOrCreateConversationRequest{
		Numbers: []*gmproto.ContactNumber{{MysteriousInt: 2, Number: phone, Number2: phone}},
	})
	if err != nil {
		return "", err
	}
	if conv := resp.GetConversation(); conv != nil {
		return conv.GetConversationID(), nil
	}

	return "", fmt.Errorf("could not open a conversation with %s (status %v)", phone, resp.GetStatus())
}

// SendText sends a text message in an existing conversation using its default SIM and sender identity.
func (c *Client) SendText(ctx context.Context, convID, text string) (*gmproto.SendMessageResponse, error) {
	cli, err := c.ready()
	if err != nil {
		return nil, err
	}
	conv, err := cli.GetConversation(ctx, convID)
	if err != nil {
		return nil, fmt.Errorf("get conversation: %w", err)
	}
	if conv.GetReadOnly() {
		return nil, fmt.Errorf("conversation %s is read-only", convID)
	}
	tmpID := "tmp_" + uuid.NewString()[:12]
	req := &gmproto.SendMessageRequest{
		ConversationID: convID,
		MessagePayload: &gmproto.MessagePayload{
			TmpID:          tmpID,
			ConversationID: convID,
			ParticipantID:  conv.GetDefaultOutgoingID(),
			TmpID2:         tmpID,
			MessageInfo: []*gmproto.MessageInfo{{
				Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: text}},
			}},
		},
		SIMPayload: conv.GetSimCard().GetSIMData().GetSIMPayload(),
		TmpID:      tmpID,
	}
	resp, err := cli.SendMessage(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetStatus() != gmproto.SendMessageResponse_SUCCESS {
		return resp, fmt.Errorf("send failed: status %v", resp.GetStatus())
	}

	return resp, nil
}

func (c *Client) MarkRead(ctx context.Context, convID, messageID string) error {
	cli, err := c.ready()
	if err != nil {
		return err
	}

	return cli.MarkRead(ctx, convID, messageID)
}
