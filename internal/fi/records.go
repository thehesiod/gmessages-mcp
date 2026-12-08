package fi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Kind is the MessageStore object type: the ListObjects filter (field 4) and the record's message_content type.
type Kind int

const (
	KindVoicemail Kind = 3
	KindCall      Kind = 6
)

// Status codes seen in object field 5 ([null,[status]]).
const (
	StatusHeard = 1 // voicemail listened to (set by BatchUpdateObjectsFlags)
	StatusNew   = 3 // voicemail not yet heard; also every outgoing call
	// Incoming calls carry 6 or 7, but neither means answered/missed: checked against the phone's
	// call log on 2026-12-05 (an answered and a missed call both had 6; a missed call had 7).
	// The store does not record whether a call was answered.
)

type Record struct {
	ID          string  `json:"id"`
	Time        string  `json:"time"`
	Direction   string  `json:"direction"`
	Name        string  `json:"name,omitempty"` // Google Contacts name of the other party
	From        string  `json:"from"`
	To          string  `json:"to,omitempty"`
	DurationSec float64 `json:"duration_sec"`
	Status      string  `json:"status"`
	StatusCode  int     `json:"status_code"`
	Transcript  string  `json:"transcript,omitempty"`
	// LocalTranscript is filled by the server from transcribe_voicemail's on-disk cache (local Whisper).
	LocalTranscript string            `json:"local_transcript,omitempty"`
	HasAudio        bool              `json:"has_audio,omitempty"`
	audioFiles      map[string]string // mime type ("audio/mp3", "audio/PCMU") -> file id
}

// OtherParty is the number that is not the user's: the caller for incoming, the callee for outgoing.
func (r Record) OtherParty() string {
	if r.Direction == "outgoing" {
		return r.To
	}

	return r.From
}

// ListRecords returns one page of calls or voicemails, newest first, plus the next page token and total count.
func (c *Client) ListRecords(ctx context.Context, kind Kind, pageSize int, pageToken string) ([]Record, string, error) {
	var token any
	if pageToken != "" {
		token = pageToken
	}
	out, err := c.Call(ctx, "ListObjects", []any{nil, nil, nil, []any{int(kind)}, nil, pageSize, token, nil, 1, nil, "message_content.message_time desc"})
	if err != nil {
		return nil, "", err
	}
	resp := arr(out)
	var recs []Record
	for _, o := range arr(at(resp, 0)) {
		rec, err := parseRecord(o)
		if err != nil {
			return nil, "", err
		}
		recs = append(recs, rec)
	}
	next, _ := at(resp, 1).(string)

	return recs, next, nil
}

// GetRecord fetches a single call or voicemail by id.
func (c *Client) GetRecord(ctx context.Context, id string) (Record, error) {
	out, err := c.Call(ctx, "GetObject", []any{id, 2})
	if err != nil {
		return Record{}, err
	}

	return parseRecord(out)
}

const (
	MimeMP3  = "audio/mp3"
	MimePCMU = "audio/PCMU" // raw 8 kHz G.711 mu-law
)

// GetAudio downloads one of a voicemail's recordings by mime type (MimeMP3 or MimePCMU).
func (c *Client) GetAudio(ctx context.Context, id, mime string) ([]byte, error) {
	rec, err := c.GetRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	fileID := rec.audioFiles[mime]
	if fileID == "" {
		return nil, fmt.Errorf("%s has no %s recording", id, mime)
	}
	// GetFile [fileId, file_view]: view 2 includes the content as base64 in field 10.
	out, err := c.Call(ctx, "GetFile", []any{fileID, 2})
	if err != nil {
		return nil, err
	}
	b64 := str(at(arr(out), 9))
	if b64 == "" {
		return nil, fmt.Errorf("GetFile %s returned no content", fileID)
	}

	return base64.StdEncoding.DecodeString(b64)
}

// MarkHeard sets the voicemails' status to heard.
func (c *Client) MarkHeard(ctx context.Context, ids []string) error {
	_, err := c.Call(ctx, "BatchUpdateObjectsFlags", []any{nil, []any{[]any{nil, []any{StatusHeard}}}, ids})

	return err
}

// Delete permanently removes a call or voicemail.
func (c *Client) Delete(ctx context.Context, id string) error {
	_, err := c.Call(ctx, "DeleteObject", []any{id})

	return err
}

// parseRecord decodes a positional MessageStore object:
//
//	[0] id
//	[3] [[sec,nanos], kind, direction(1 in / 2 out), [from,1], [[to,1]], _, _, _, _, [durSec,nanos]]
//	[4] [null,[status]]
//	[6] [null,[attachments...]]; attachment [2]=="audio/transcript" holds [9]=[type,[conf,[[word,_,_,conf]...]]]
func parseRecord(raw any) (Record, error) {
	o := arr(raw)
	id, _ := at(o, 0).(string)
	meta := arr(at(o, 3))
	if id == "" || meta == nil {
		return Record{}, fmt.Errorf("unexpected record shape: %.200v", raw)
	}
	rec := Record{
		ID:          id,
		Time:        tsToTime(at(meta, 0)),
		From:        str(at(arr(at(meta, 3)), 0)),
		DurationSec: tsToSeconds(at(meta, 9)),
	}
	if to := arr(at(meta, 4)); len(to) > 0 {
		rec.To = str(at(arr(to[0]), 0))
	}
	kind := Kind(num(at(meta, 1)))
	switch num(at(meta, 2)) {
	case 1:
		rec.Direction = "incoming"
	case 2:
		rec.Direction = "outgoing"
	default:
		rec.Direction = fmt.Sprint(at(meta, 2))
	}
	status := num(at(arr(at(arr(at(o, 4)), 1)), 0))
	rec.Status = statusName(kind, rec.Direction, status)
	rec.StatusCode = status

	for _, att := range arr(at(arr(at(o, 6)), 1)) {
		a := arr(att)
		if mime := str(at(a, 4)); strings.HasPrefix(mime, "audio/") {
			if rec.audioFiles == nil {
				rec.audioFiles = map[string]string{}
			}
			rec.audioFiles[mime] = str(at(a, 0))
			rec.HasAudio = true
		}
		if str(at(a, 2)) != "audio/transcript" {
			continue
		}
		var words []string
		for _, w := range arr(at(arr(at(arr(at(a, 9)), 1)), 1)) {
			words = append(words, str(at(arr(w), 0)))
		}
		rec.Transcript = strings.Join(words, " ")
	}

	return rec, nil
}

func statusName(kind Kind, direction string, status int) string {
	switch {
	case kind == KindVoicemail && status == StatusHeard:
		return "heard"
	case kind == KindVoicemail && status == StatusNew:
		return "new"
	case kind == KindCall:
		return direction
	}

	return fmt.Sprintf("unknown(%d)", status)
}

func arr(v any) []any {
	a, _ := v.([]any)
	return a
}

func at(a []any, i int) any {
	if i < len(a) {
		return a[i]
	}

	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// num reads an int from a json.Number or a numeric string (int64 fields arrive as strings).
func num(v any) int {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}

	return 0
}

func tsToSeconds(v any) float64 {
	ts := arr(v)
	if ts == nil {
		return 0
	}

	return float64(num(at(ts, 0))) + float64(num(at(ts, 1)))/1e9
}

func tsToTime(v any) string {
	ts := arr(v)
	if ts == nil {
		return ""
	}

	return time.Unix(int64(num(at(ts, 0))), int64(num(at(ts, 1)))).Local().Format(time.RFC3339)
}
