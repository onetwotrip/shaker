package shaker

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"
)

func TestLoopSendMessage(t *testing.T) {
	t.Run("находит канал по имени один раз и отправляет пост с вложением", func(t *testing.T) {
		var channelRequests int
		var posts []loopPost
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer token" {
				t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
			}
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/teams/team/channels/name/cron":
				channelRequests++
				w.Write([]byte(`{"id":"channel-id","name":"cron"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/v4/posts":
				var post loopPost
				if err := json.NewDecoder(r.Body).Decode(&post); err != nil {
					t.Errorf("decode post: %s", err)
				}
				posts = append(posts, post)
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(`{"id":"post-id"}`))
			default:
				t.Errorf("неожиданный запрос %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		client := newLoopClient(server.URL+"/", "token", "team", "cron")
		job := RunJob{
			request: request{name: "daily report", url: "http://localhost/api"},
			clients: &clients{loop: client},
		}
		checkResponseStatusCode(job, http.StatusInternalServerError, 1.5)
		loopSendInfoMessage(client, "Shaker service", "Started", "", 0)

		if channelRequests != 1 {
			t.Errorf("запросов канала = %d, want 1", channelRequests)
		}
		if len(posts) != 2 {
			t.Fatalf("постов = %d, want 2", len(posts))
		}
		post := posts[0]
		if post.ChannelID != "channel-id" || len(post.Props.Attachments) != 1 {
			t.Fatalf("post = %+v", post)
		}
		attachment := post.Props.Attachments[0]
		hostname, err := os.Hostname()
		if err != nil {
			t.Fatal(err)
		}
		wantFields := []loopAttachmentField{
			{Title: "Shaker host", Value: hostname},
			{Title: "Job", Value: "daily report"},
			{Title: "Error", Value: "Response code: 500"},
			{Title: "URL", Value: "http://localhost/api"},
			{Title: "Elapsed time", Value: "1.50"},
		}
		if attachment.Color != "#ff0000" || !reflect.DeepEqual(attachment.Fields, wantFields) {
			t.Errorf("attachment = %+v, want red attachment with fields %+v", attachment, wantFields)
		}
	})

	t.Run("возвращает ошибку Loop с кодом и телом ответа", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"message":"no permission"}`))
		}))
		defer server.Close()

		client := newLoopClient(server.URL, "token", "team", "cron")
		err := client.postAttachment(loopAttachment{})
		if err == nil {
			t.Fatal("ожидалась ошибка")
		}
		if got := err.Error(); got != `GET /api/v4/teams/team/channels/name/cron: status 403: {"message":"no permission"}` {
			t.Errorf("err = %s", got)
		}
	})

	t.Run("пишет в лог код и ответ при отказе в публикации", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v4/teams/team/channels/name/cron":
				w.Write([]byte(`{"id":"channel-id"}`))
			case "/api/v4/posts":
				http.Error(w, "permission denied", http.StatusForbidden)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		var output bytes.Buffer
		previous := log.StandardLogger().Out
		log.SetOutput(&output)
		defer log.SetOutput(previous)

		client := newLoopClient(server.URL, "token", "team", "cron")
		loopSendInfoMessage(client, "Shaker service", "Started", "", 0)
		if !strings.Contains(output.String(), "can't send loop message: POST /api/v4/posts: status 403: permission denied") {
			t.Errorf("log = %s", &output)
		}
	})

	t.Run("сохраняет статус и полученную часть ответа при обрыве", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte("upstream unavailable"))
		}))
		defer server.Close()

		client := newLoopClient(server.URL, "token", "team", "cron")
		err := client.postAttachment(loopAttachment{})
		if err == nil || !strings.Contains(err.Error(), "status 502: upstream unavailable") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("без настроенного Loop ничего не отправляет", func(t *testing.T) {
		loopSendErrorMessage(nil, "job", "text", "", 0)
	})
}
