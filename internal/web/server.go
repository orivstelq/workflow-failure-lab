package web

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"

	"github.com/orivstelq/workflow-failure-lab/internal/lab"
)

//go:embed assets/*
var assets embed.FS

type handler struct {
	store *lab.Workspace
	host  string
	token string
}

func New(store *lab.Workspace, host string) http.Handler {
	key := make([]byte, 32)
	rand.Read(key)
	h := &handler{store, host, hex.EncodeToString(key)}
	mux := http.NewServeMux()
	for _, a := range []struct{ path, file, content string }{
		{"/{$}", "index.html", "text/html; charset=utf-8"},
		{"/app.js", "app.js", "text/javascript; charset=utf-8"},
		{"/style.css", "style.css", "text/css; charset=utf-8"},
		{"/evidence.js", "evidence.js", "text/javascript; charset=utf-8"},
	} {
		mux.HandleFunc("GET "+a.path, func(w http.ResponseWriter, _ *http.Request) {
			b, err := assets.ReadFile("assets/" + a.file)
			if err != nil {
				h.fail(w, err)
				return
			}
			w.Header().Set("Content-Type", a.content)
			_, _ = w.Write(b)
		})
	}
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, _ *http.Request) {
		send(w, http.StatusOK, struct {
			Token string `json:"token"`
		}{h.token})
	})
	mux.HandleFunc("GET /api/scenarios", func(w http.ResponseWriter, _ *http.Request) {
		result, err := h.store.Scenarios()
		h.respond(w, result, err)
	})
	mux.HandleFunc("GET /api/scenarios/{id}", func(w http.ResponseWriter, r *http.Request) {
		result, err := h.store.Scenario(r.PathValue("id"))
		h.respond(w, result, err)
	})
	mux.HandleFunc("GET /api/example", func(w http.ResponseWriter, _ *http.Request) {
		result, err := lab.Example()
		h.respond(w, result, err)
	})
	mux.HandleFunc("POST /api/scenarios", h.save)
	mux.HandleFunc("POST /api/validate", func(w http.ResponseWriter, r *http.Request) {
		raw, ok := readBody(w, r, lab.MaxScenario)
		if !ok {
			return
		}
		scenario, err := lab.ParseScenario(raw)
		h.respond(w, scenario, err)
	})
	mux.HandleFunc("GET /api/runs", func(w http.ResponseWriter, _ *http.Request) {
		result, err := h.store.Runs()
		h.respond(w, result, err)
	})
	executionSlots := make(chan struct{}, 4)
	mux.HandleFunc("POST /api/runs", limitExecutions(executionSlots, h.run))
	mux.HandleFunc("GET /api/runs/{id}", h.inspect)
	mux.HandleFunc("GET /api/runs/{id}/recording", h.export)
	mux.HandleFunc("GET /api/compare", h.compare)
	mux.HandleFunc("POST /api/replay", limitExecutions(executionSlots, h.replay))
	mux.HandleFunc("GET /api/suite", func(w http.ResponseWriter, _ *http.Request) {
		d, err := lab.ExampleSuite()
		h.respond(w, d, err)
	})
	mux.HandleFunc("POST /api/qualify", limitExecutions(executionSlots, h.qualify))
	mux.HandleFunc("POST /api/import", limitExecutions(executionSlots, h.importRecording))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		origin := r.Header.Get("Origin")
		if len(r.Header.Values("Origin")) > 1 || len(r.Header.Values("Sec-Fetch-Site")) > 1 || r.Host != h.host || origin != "" && origin != "http://"+h.host ||
			r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			send(w, http.StatusForbidden, problem{Error: "Request must originate from this loopback workspace."})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if len(r.Header.Values("X-WFLab-Token")) != 1 || len(r.Header.Values("Content-Type")) != 1 || origin != "http://"+h.host || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-WFLab-Token")), []byte(h.token)) != 1 {
				send(w, http.StatusForbidden, problem{Error: "Workspace request protection rejected this request."})
				return
			}
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/json" {
				send(w, http.StatusUnsupportedMediaType, problem{Error: "Use application/json."})
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// Run and replay share a per-server budget. Reads remain available while it is full.
func limitExecutions(slots chan struct{}, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			next(w, r)
		default:
			send(w, http.StatusTooManyRequests, problem{Error: "Run and replay capacity reached. Try again after an execution finishes."})
		}
	}
}

type problem struct {
	Error  string              `json:"error"`
	Fields lab.ValidationError `json:"fields,omitempty"`
}

func send(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}

func (h *handler) respond(w http.ResponseWriter, result any, err error) {
	if err != nil {
		h.fail(w, err)
		return
	}
	send(w, http.StatusOK, result)
}

func (h *handler) fail(w http.ResponseWriter, err error) {
	var fields lab.ValidationError
	switch {
	case errors.As(err, &fields):
		send(w, http.StatusUnprocessableEntity, problem{err.Error(), fields})
	case errors.Is(err, lab.ErrInvalidRecording):
		send(w, http.StatusUnprocessableEntity, problem{Error: err.Error()})
	case errors.Is(err, lab.ErrNotFound):
		send(w, http.StatusNotFound, problem{Error: err.Error()})
	case errors.Is(err, lab.ErrConflict), errors.Is(err, lab.ErrIncomplete):
		send(w, http.StatusConflict, problem{Error: err.Error()})
	default:
		log.Printf("workspace request failed (%T)", err)
		send(w, http.StatusInternalServerError, problem{Error: "The workspace operation failed. Check the server log."})
	}
}

func readBody(w http.ResponseWriter, r *http.Request, limit int) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(limit)))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		send(w, http.StatusRequestEntityTooLarge, problem{Error: "JSON request exceeds the size limit."})
		return nil, false
	}
	if err != nil {
		send(w, http.StatusBadRequest, problem{Error: "Could not read JSON request."})
		return nil, false
	}
	return data, true
}

func readJSON(w http.ResponseWriter, r *http.Request, limit int, dst any) bool {
	data, ok := readBody(w, r, limit)
	if !ok {
		return false
	}
	if err := lab.Decode(data, dst, limit); err != nil {
		send(w, http.StatusBadRequest, problem{Error: err.Error()})
		return false
	}
	return true
}

func (h *handler) save(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string       `json:"id"`
		Revision int          `json:"revision"`
		Scenario lab.Scenario `json:"scenario"`
	}
	if readJSON(w, r, lab.MaxScenario+1024, &req) {
		result, err := h.store.Save(req.ID, req.Revision, req.Scenario)
		h.respond(w, result, err)
	}
}

func (h *handler) run(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Revision int    `json:"revision"`
	}
	if !readJSON(w, r, 1024, &req) {
		return
	}
	saved, err := h.store.Scenario(req.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	if req.Revision != saved.Revision {
		h.fail(w, lab.ErrConflict)
		return
	}
	run, err := h.store.Run(saved.Scenario, saved.ID)
	h.respond(w, run, err)
}

type invariantReview struct {
	PolicyVersion int           `json:"policyVersion"`
	Verdict       string        `json:"verdict"`
	Findings      []lab.Finding `json:"findings"`
	Error         string        `json:"error,omitempty"`
}

func (h *handler) inspect(w http.ResponseWriter, r *http.Request) {
	run, err := h.store.Inspect(r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	policy := lab.DefaultPolicy(run.Recording.Scenario)
	findings, err := lab.Evaluate(run.Recording, policy)
	review := invariantReview{PolicyVersion: policy.Version, Verdict: lab.FindingsVerdict(findings), Findings: findings}
	if err != nil {
		review.Error = err.Error()
	}
	send(w, http.StatusOK, struct {
		lab.RunDetail
		Review invariantReview `json:"review"`
	}{run, review})
}

func (h *handler) export(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	data, err := h.store.Export(id)
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "wflab-"+id+".json"))
	_, _ = w.Write(data)
}

func (h *handler) compare(w http.ResponseWriter, r *http.Request) {
	left, err := h.store.Inspect(r.URL.Query().Get("left"))
	if err != nil {
		h.fail(w, err)
		return
	}
	right, err := h.store.Inspect(r.URL.Query().Get("right"))
	if err != nil {
		h.fail(w, err)
		return
	}
	send(w, http.StatusOK, lab.Compare(left, right))
}

func (h *handler) replay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, 1024, &req) {
		return
	}
	data, err := h.store.Export(req.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	result, err := lab.Replay(data)
	h.respond(w, result, err)
}

func (h *handler) qualify(w http.ResponseWriter, r *http.Request) {
	raw, ok := readBody(w, r, lab.MaxSuite)
	if !ok {
		return
	}
	d, err := lab.ParseSuite(raw)
	if err != nil {
		var fields lab.ValidationError
		errors.As(err, &fields)
		send(w, http.StatusUnprocessableEntity, problem{Error: err.Error(), Fields: fields})
		return
	}
	report, err := lab.Qualify(r.Context(), d)
	h.respond(w, report, err)
}

func (h *handler) importRecording(w http.ResponseWriter, r *http.Request) {
	raw, ok := readBody(w, r, lab.MaxRecording)
	if !ok {
		return
	}
	run, report, err := h.store.Import(raw)
	if err != nil {
		h.fail(w, err)
		return
	}
	if !report.Verified {
		send(w, http.StatusConflict, struct {
			Error  string           `json:"error"`
			Replay lab.ReplayResult `json:"replay"`
		}{"Replay diverged. No run imported.", report})
		return
	}
	send(w, http.StatusCreated, run.RunSummary)
}
