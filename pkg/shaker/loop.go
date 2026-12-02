package shaker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

type loopClient struct {
	url     string
	token   string
	team    string
	channel string
	http    *http.Client

	mu        sync.Mutex
	channelID string
}

type loopAttachmentField struct {
	Title string `json:"title"`
	Value string `json:"value"`
}

type loopAttachment struct {
	Color  string                `json:"color"`
	Fields []loopAttachmentField `json:"fields"`
}

type loopPost struct {
	ChannelID string `json:"channel_id"`
	Message   string `json:"message"`
	Props     struct {
		Attachments []loopAttachment `json:"attachments"`
	} `json:"props"`
}

func (s *Shaker) isLoopEnabled() bool {
	return s.config.Loop.Enabled
}

func (s *Shaker) createLoopConnection() {
	s.Log().Infof("Using loop channel %s", s.config.Loop.Channel)
	s.connectors.loop = newLoopClient(s.config.Loop.URL, s.config.Loop.Token, s.config.Loop.Team, s.config.Loop.Channel)
}

func newLoopClient(baseURL string, token string, team string, channel string) *loopClient {
	return &loopClient{
		url:     strings.TrimRight(baseURL, "/"),
		token:   token,
		team:    team,
		channel: channel,
		http:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *loopClient) request(method string, path string, body interface{}, result interface{}) error {
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}

	req, err := http.NewRequest(method, c.url+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s %s: status %d: %s (reading response: %w)", method, path, resp.StatusCode, respBody, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, respBody)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(respBody, result)
}

func (c *loopClient) getChannelID() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.channelID != "" {
		return c.channelID, nil
	}

	var channel struct {
		ID string `json:"id"`
	}
	path := fmt.Sprintf("/api/v4/teams/%s/channels/name/%s", url.PathEscape(c.team), url.PathEscape(c.channel))
	if err := c.request(http.MethodGet, path, nil, &channel); err != nil {
		return "", err
	}
	if channel.ID == "" {
		return "", fmt.Errorf("channel %s not found", c.channel)
	}
	c.channelID = channel.ID
	return c.channelID, nil
}

func (c *loopClient) postAttachment(attachment loopAttachment) error {
	channelID, err := c.getChannelID()
	if err != nil {
		return err
	}

	post := loopPost{ChannelID: channelID, Message: "shaker info"}
	post.Props.Attachments = []loopAttachment{attachment}
	return c.request(http.MethodPost, "/api/v4/posts", post, nil)
}

func loopSendMessage(client *loopClient, name string, text string, color string, severity string, url string, elapsedTime float64) {
	if client == nil {
		return
	}

	hostname, err := os.Hostname()
	if err != nil {
		log.Errorf("can't get hostname: %s", err)
	}

	attachment := loopAttachment{
		Color: color,
		Fields: []loopAttachmentField{
			{Title: "Shaker host", Value: hostname},
			{Title: "Job", Value: name},
			{Title: severity, Value: text},
		},
	}

	if url != "" {
		attachment.Fields = append(attachment.Fields, loopAttachmentField{Title: "URL", Value: url})
	}

	if elapsedTime > float64(0) {
		attachment.Fields = append(attachment.Fields, loopAttachmentField{Title: "Elapsed time", Value: fmt.Sprintf("%.2f", elapsedTime)})
	}

	if err := client.postAttachment(attachment); err != nil {
		log.Errorf("can't send loop message: %s", err)
	}
}

func loopSendInfoMessage(client *loopClient, name string, text string, url string, elapsedTime float64) {
	loopSendMessage(client, name, text, "#008000", "Info", url, elapsedTime)
}

func loopSendWarningMessage(client *loopClient, name string, text string, url string, elapsedTime float64) {
	loopSendMessage(client, name, text, "#FFFF00", "Warning", url, elapsedTime)
}

func loopSendErrorMessage(client *loopClient, name string, text string, url string, elapsedTime float64) {
	loopSendMessage(client, name, text, "#ff0000", "Error", url, elapsedTime)
}
