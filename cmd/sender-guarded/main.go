// This is sender-vulnerable with the dial-time guard applied. Compare the two
// files with: diff -u cmd/sender-vulnerable/main.go cmd/sender-guarded/main.go
package main

import (
	"encoding/json"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Webhook struct {
	ID          int       `json:"id"`
	Time        time.Time `json:"time"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	ContentType string    `json:"content_type"`
	Body        string    `json:"body"`
}

type replayRequest struct {
	ID int `json:"id"`
}

type replayResult struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type WebhookTarget struct {
	ID  int    `json:"id"`
	URL string `json:"url"`
}

type saveTargetRequest struct {
	URL string `json:"url"`
}

var (
	mu           sync.Mutex
	webhooks     []Webhook
	targets      []WebhookTarget
	nextHookID   = 1
	nextTargetID = 1
	httpClient   = NewWebhookClient(10*time.Second, allowedFromEnv())
	panelTmpl    = template.Must(template.New("panel").Parse(panelHTML))
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/webhook", receiveWebhook)
	mux.HandleFunc("/events", listWebhooks)
	mux.HandleFunc("/webhooks", manageTargets)
	mux.HandleFunc("/panel", showPanel)
	mux.HandleFunc("/send", sendToTarget)

	log.Println("sender listening on http://127.0.0.1:9090/panel")
	log.Fatal(http.ListenAndServe("127.0.0.1:9090", mux))
}

func receiveWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "could not read request", http.StatusBadRequest)
		return
	}

	mu.Lock()
	hook := Webhook{
		ID:          nextHookID,
		Time:        time.Now(),
		Method:      r.Method,
		Path:        r.URL.Path,
		ContentType: r.Header.Get("Content-Type"),
		Body:        string(body),
	}
	nextHookID++
	webhooks = append(webhooks, hook)
	mu.Unlock()

	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte("webhook stored"))
}

func listWebhooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}

	mu.Lock()
	items := append([]Webhook(nil), webhooks...)
	mu.Unlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(items)
}

func showPanel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}

	mu.Lock()
	items := append([]WebhookTarget(nil), targets...)
	mu.Unlock()

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := panelTmpl.Execute(w, items); err != nil {
		log.Printf("could not render panel: %v", err)
	}
}

func manageTargets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		mu.Lock()
		items := append([]WebhookTarget(nil), targets...)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(items)
	case http.MethodPost:
		defer r.Body.Close()
		var input saveTargetRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		target, err := url.ParseRequestURI(strings.TrimSpace(input.URL))
		if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
			http.Error(w, "URL must start with http:// or https://", http.StatusBadRequest)
			return
		}

		mu.Lock()
		for _, saved := range targets {
			if saved.URL == target.String() {
				mu.Unlock()
				http.Error(w, "this URL is already saved", http.StatusConflict)
				return
			}
		}
		saved := WebhookTarget{ID: nextTargetID, URL: target.String()}
		nextTargetID++
		targets = append(targets, saved)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(saved)
	default:
		http.Error(w, "use GET or POST", http.StatusMethodNotAllowed)
	}
}

func sendToTarget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()

	var input replayRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}

	mu.Lock()
	var target *WebhookTarget
	for i := range targets {
		if targets[i].ID == input.ID {
			selected := targets[i]
			target = &selected
			break
		}
	}
	mu.Unlock()
	if target == nil {
		http.Error(w, "saved URL not found", http.StatusNotFound)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.URL, nil)
	if err != nil {
		http.Error(w, "could not build request", http.StatusBadRequest)
		return
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		log.Printf("send target=%d: %v", target.ID, err) // detail stays in the server's log
		http.Error(w, "delivery failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(replayResult{Status: resp.StatusCode, Body: strings.TrimSpace(string(responseBody))})
}

const panelHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Webhook panel</title>
  <style>
    body { font: 15px/1.5 system-ui, sans-serif; max-width: 1000px; margin: 32px auto; padding: 0 16px; color: #202124; }
    h1 { margin-bottom: 8px; }
    .target { display: flex; gap: 8px; margin: 20px 0; }
    input { flex: 1; min-width: 180px; padding: 10px; }
    button { padding: 9px 13px; cursor: pointer; }
    table { border-collapse: collapse; width: 100%; }
    th, td { text-align: left; vertical-align: top; border-bottom: 1px solid #ddd; padding: 10px 8px; }
    pre { white-space: pre-wrap; overflow-wrap: anywhere; max-width: 420px; margin: 0; }
    #result { white-space: pre-wrap; }
  </style>
</head>
<body>
  <h1>Webhook panel</h1>
  <p><a href="/panel">Refresh list</a></p>
  <p>Save a webhook URL. The button in the list sends a GET request to that URL.</p>
  <div class="target">
    <input id="target" type="url" placeholder="https://example.com/webhook" aria-label="Target URL" required>
    <button type="button" onclick="saveTarget()">Save</button>
  </div>
  <p id="result" role="status"></p>
  {{if .}}
  <table>
    <thead><tr><th>ID</th><th>Webhook URL</th><th></th></tr></thead>
    <tbody>
    {{range .}}
      <tr>
        <td>{{.ID}}</td>
        <td>{{.URL}}</td>
        <td><button type="button" onclick="sendToTarget({{.ID}})">Send request</button></td>
      </tr>
    {{end}}
    </tbody>
  </table>
  {{else}}
  <p>No URL saved yet.</p>
  {{end}}
  <script>
    const targetInput = document.getElementById('target');
    targetInput.value = sessionStorage.getItem('webhookURL') || '';
    targetInput.addEventListener('input', () => sessionStorage.setItem('webhookURL', targetInput.value));

    async function saveTarget() {
      const url = targetInput.value.trim();
      const result = document.getElementById('result');
      if (!url) { result.textContent = 'Enter a webhook URL first.'; return; }
      result.textContent = 'Saving URL...';
      try {
        const response = await fetch('/webhooks', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ url })
        });
        if (!response.ok) throw new Error(await response.text());
        window.location.reload();
      } catch (error) {
        result.textContent = 'Save failed: ' + error.message;
      }
    }

    async function sendToTarget(id) {
      const result = document.getElementById('result');
      result.textContent = 'Sending request...';
      try {
        const response = await fetch('/send', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id })
        });
        const responseText = await response.text();
        let data;
        try { data = JSON.parse(responseText); }
        catch { data = { error: responseText }; }
        if (!response.ok) throw new Error(data.body || data.error || response.statusText);
        result.textContent = 'Target response: HTTP ' + data.status + '\n' + data.body;
      } catch (error) {
        result.textContent = 'Send failed: ' + error.message;
      }
    }
  </script>
</body>
</html>`
