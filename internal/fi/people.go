package fi

import (
	"context"
	"encoding/json"
)

// LookupRaw resolves phone numbers against the user's Google Contacts (raw positional response).
func (c *Client) LookupRaw(ctx context.Context, numbers []string) (any, error) {
	body, err := json.Marshal([]any{
		numbers, 3, 2, nil,
		[]any{nil, nil, nil, []any{"nova-voice-web"}},
		[]any{[]any{[]any{"person.name", "person.metadata", "person.person_id", "person.phone"}}, nil, []any{2}},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		[]any{1},
	})
	if err != nil {
		return nil, err
	}

	return c.post(ctx, "ListPeopleByKnownId", peopleURL, peopleAPIKey, body)
}

// ContactNames maps E.164 numbers to Google Contacts display names; numbers without a contact are absent.
//
// Response: [ [[number,[personId]]...], [[personId,[personId, meta, [[fieldMeta, displayName, ...]], ...]]...] ]
func (c *Client) ContactNames(ctx context.Context, numbers []string) (map[string]string, error) {
	names := map[string]string{}
	if len(numbers) == 0 {
		return names, nil
	}
	out, err := c.LookupRaw(ctx, numbers)
	if err != nil {
		return nil, err
	}
	resp := arr(out)
	byPerson := map[string]string{}
	for _, p := range arr(at(resp, 1)) {
		person := arr(at(arr(p), 1))
		if name := str(at(arr(at(arr(at(person, 2)), 0)), 1)); name != "" {
			byPerson[str(at(person, 0))] = name
		}
	}
	for _, m := range arr(at(resp, 0)) {
		pair := arr(m)
		if name := byPerson[str(at(arr(at(pair, 1)), 0))]; name != "" {
			names[str(at(pair, 0))] = name
		}
	}

	return names, nil
}

// AddContactNames fills Record.Name with the contact name of the other party.
func (c *Client) AddContactNames(ctx context.Context, recs []Record) error {
	seen := map[string]bool{}
	var numbers []string
	for _, r := range recs {
		if n := r.OtherParty(); n != "" && !seen[n] {
			seen[n] = true
			numbers = append(numbers, n)
		}
	}
	names, err := c.ContactNames(ctx, numbers)
	if err != nil {
		return err
	}
	for i := range recs {
		recs[i].Name = names[recs[i].OtherParty()]
	}

	return nil
}
