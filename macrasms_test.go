package macrasms

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T, status int, reply map[string]interface{}, check func(r *http.Request, body []byte)) *Client {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if check != nil {
			check(r, b)
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(ts.Close)
	c := NewClient("TEST", "k1")
	c.BaseURL = ts.URL + "/api/v1/"
	return c
}

func TestSend(t *testing.T) {
	c := server(t, 200, map[string]interface{}{"success": true, "message_id": 7, "status": "pending", "sender_id": "TEST",
		"total_recipients": 2, "segments_per_message": 1, "credits_deducted": 2, "balance_remaining": 98},
		func(r *http.Request, b []byte) {
			if r.Method != "POST" || r.URL.Path != "/api/v1/" {
				t.Errorf("got %s %s", r.Method, r.URL.Path)
			}
			if r.Header.Get("Authorization") != "Bearer k1" || r.Header.Get("X-Sender-Id") != "TEST" {
				t.Errorf("bad auth headers")
			}
			if strings.Contains(r.URL.String(), "k1") {
				t.Errorf("api key leaked into the url")
			}
			var m map[string]string
			_ = json.Unmarshal(b, &m)
			if m["recipients"] != "0712345678,0722000111" || m["message_text"] != "Hi" {
				t.Errorf("bad body %s", b)
			}
		})
	res, err := c.Send(context.Background(), []string{"0712345678", " 0722000111 "}, "Hi")
	if err != nil || res.MessageID != 7 || res.BalanceRemaining != 98 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestBalanceAndStatus(t *testing.T) {
	c := server(t, 200, map[string]interface{}{"success": true, "balance": 41}, func(r *http.Request, _ []byte) {
		if r.URL.Path != "/api/v1/balance/" {
			t.Errorf("path %s", r.URL.Path)
		}
	})
	if b, err := c.Balance(context.Background()); err != nil || b != 41 {
		t.Fatalf("balance %d %v", b, err)
	}
	c = server(t, 200, map[string]interface{}{"success": true, "message_id": 5, "status": "sent", "total_recipients": 1, "successful_count": 1},
		func(r *http.Request, _ []byte) {
			if r.URL.Path != "/api/v1/messages/" || r.URL.Query().Get("id") != "5" {
				t.Errorf("url %s", r.URL)
			}
		})
	if st, err := c.MessageStatus(context.Background(), 5); err != nil || st.Status != "sent" {
		t.Fatalf("status %+v %v", st, err)
	}
}

func TestErrors(t *testing.T) {
	for code, kind := range map[int]error{400: ErrValidation, 401: ErrAuthentication, 402: ErrInsufficientBalance,
		403: ErrAccountSuspended, 404: ErrNotFound, 429: ErrRateLimited, 500: ErrAPI} {
		c := server(t, code, map[string]interface{}{"success": false, "error": "e", "required": 4, "available": 1, "retry_after": 6}, nil)
		_, err := c.Send(context.Background(), []string{"0712345678"}, "x")
		var ae *APIError
		if !errors.Is(err, kind) || !errors.As(err, &ae) || ae.Status != code {
			t.Errorf("HTTP %d: got %v", code, err)
		}
		if code == 402 {
			if v, ok := ae.Int("required"); !ok || v != 4 {
				t.Errorf("required missing")
			}
		}
	}
}

func TestSchedule(t *testing.T) {
	var got map[string]string
	c := server(t, 200, map[string]interface{}{"success": true, "scheduled": true, "schedule_id": 41, "status": "scheduled",
		"send_at": "2026-12-25T09:30:00+03:00", "sender_id": "TEST", "total_recipients": 1, "segments_per_message": 1,
		"credits_deducted": 1, "balance_remaining": 9},
		func(r *http.Request, b []byte) { got = nil; _ = json.Unmarshal(b, &got) })
	eat := time.FixedZone("EAT", 3*3600)
	res, err := c.Schedule(context.Background(), []string{"0712345678"}, "Hi", time.Date(2026, 12, 25, 9, 30, 0, 0, eat))
	if err != nil {
		t.Fatal(err)
	}
	if got["send_at"] != "2026-12-25T09:30:00+03:00" {
		t.Errorf("send_at = %q", got["send_at"])
	}
	if !res.Scheduled || res.ScheduleID != 41 || res.MessageID != 0 || res.Status != "scheduled" {
		t.Errorf("bad result %+v", res)
	}
	if _, err := c.Schedule(context.Background(), []string{"0712345678"}, "Hi", time.Time{}); !errors.Is(err, ErrValidation) {
		t.Errorf("zero time should be a validation error, got %v", err)
	}
	if _, err := c.Send(context.Background(), []string{"0712345678"}, "Hi"); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["send_at"]; ok {
		t.Errorf("Send must not set send_at")
	}
}

func TestScheduledListAndCancel(t *testing.T) {
	one := map[string]interface{}{"schedule_id": 41, "status": "queued", "send_at": "2026-12-25T09:30:00+03:00",
		"total_recipients": 2, "credits": 2, "message_ids": []int{9001}}
	c := server(t, 200, map[string]interface{}{"success": true, "schedule_id": 41, "status": "queued", "message_ids": []int{9001}},
		func(r *http.Request, b []byte) {
			if r.URL.Path != "/api/v1/scheduled/" || r.URL.Query().Get("id") != "41" {
				t.Errorf("got %s ?%s", r.URL.Path, r.URL.RawQuery)
			}
		})
	st, err := c.Scheduled(context.Background(), 41)
	if err != nil || st.Status != "queued" || len(st.MessageIDs) != 1 || st.MessageIDs[0] != 9001 {
		t.Fatalf("scheduled: %+v %v", st, err)
	}
	c = server(t, 200, map[string]interface{}{"success": true, "upcoming": []interface{}{one}, "recent": []interface{}{}}, nil)
	l, err := c.ListScheduled(context.Background())
	if err != nil || len(l.Upcoming) != 1 || len(l.Recent) != 0 {
		t.Fatalf("list: %+v %v", l, err)
	}
	c = server(t, 200, map[string]interface{}{"success": true, "scheduled": []interface{}{one}}, nil)
	if l, err = c.ListScheduled(context.Background()); err != nil || len(l.Upcoming) != 1 {
		t.Fatalf("sandbox list: %+v %v", l, err)
	}
	var body map[string]int64
	c = server(t, 200, map[string]interface{}{"success": true, "schedule_id": 41, "status": "cancelled", "credits_refunded": 2, "balance_remaining": 50},
		func(r *http.Request, b []byte) {
			if r.Method != "POST" || r.URL.Path != "/api/v1/scheduled/cancel/" {
				t.Errorf("got %s %s", r.Method, r.URL.Path)
			}
			_ = json.Unmarshal(b, &body)
		})
	cr, err := c.CancelScheduled(context.Background(), 41)
	if err != nil || cr.CreditsRefunded != 2 || cr.BalanceRemaining != 50 || body["id"] != 41 {
		t.Fatalf("cancel: %+v %v %v", cr, err, body)
	}
	c = server(t, 409, map[string]interface{}{"success": false, "error": "gone", "status": "queued"}, nil)
	_, err = c.CancelScheduled(context.Background(), 41)
	var ae *APIError
	if !errors.Is(err, ErrConflict) || !errors.As(err, &ae) || ae.Body["status"] != "queued" {
		t.Fatalf("409: %v", err)
	}
}

func TestSegmentsMatchServer(t *testing.T) {
	raw, err := os.ReadFile("testdata/segment_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []struct {
		Text     string `json:"text"`
		Segments int    `json:"segments"`
	}
	_ = json.Unmarshal(raw, &vs)
	for _, v := range vs {
		if got := Segments(v.Text); got != v.Segments {
			t.Errorf("%q: got %d want %d", v.Text[:min(len(v.Text), 20)], got, v.Segments)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
