// Package server is the HTTP entry point that takes work in and reports on it. It does not
// authenticate: the Application is created with IAM access authentication, so the platform only
// lets callers holding application.applications.invoke reach it.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	maxBodyBytes = 64 << 10
	maxKeyBytes  = 200
	// maxDependencies is how much work one piece of work may name to depend on.
	maxDependencies = 20

	// principalHeader is who the platform let through. It is a record, not a proof: a workload of the
	// same Environment can set it to anything.
	principalHeader = "X-Minerva-Principal-Id"
	keyHeader       = "Idempotency-Key"
)

// Works is what the entry point needs of the work. Another trigger (a GitHub webhook, a schedule)
// uses the same Submit.
type Works interface {
	Submit(ctx context.Context, submission work.Submission) (work.Work, error)
	Get(ctx context.Context, id string) (work.Work, error)
	List(ctx context.Context) ([]work.Work, error)
	Cancel(ctx context.Context, id, by string) (work.Work, error)
	Answer(ctx context.Context, id string, number int, answer, by string) (work.Work, error)
	Pause(ctx context.Context, by string) error
	Resume(ctx context.Context, by string) error
	Status(ctx context.Context) (work.Status, error)
	Healthy() bool
}

type submitRequest struct {
	Issue     string        `json:"issue"`
	Priority  work.Priority `json:"priority"`
	DependsOn []string      `json:"depends_on"`
}

type answerRequest struct {
	Answer string `json:"answer"`
}

type handler struct{ works Works }

// New returns the handler. README.md lists the paths.
func New(works Works) http.Handler {
	h := handler{works}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("GET /status", h.status)
	mux.HandleFunc("GET /works", h.list)
	mux.HandleFunc("GET /works/{id}", h.get)
	mux.HandleFunc("POST /works", jsonOnly(h.submit))
	mux.HandleFunc("POST /works/{id}/cancel", jsonOnly(h.cancel))
	mux.HandleFunc("POST /works/{id}/questions/{number}/answer", jsonOnly(h.answer))
	mux.HandleFunc("POST /pause", jsonOnly(h.change(works.Pause)))
	mux.HandleFunc("POST /resume", jsonOnly(h.change(works.Resume)))
	return mux
}

// jsonOnly refuses what a form on another site could make a browser send.
func jsonOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		next(w, r)
	}
}

func (h handler) health(w http.ResponseWriter, _ *http.Request) {
	if !h.works.Healthy() {
		writeError(w, http.StatusInternalServerError, "the worker is stuck")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h handler) status(w http.ResponseWriter, r *http.Request) {
	got, err := h.works.Status(r.Context())
	respond(w, http.StatusOK, got, err)
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	got, err := h.works.List(r.Context())
	respond(w, http.StatusOK, map[string]any{"works": append([]work.Work{}, got...)}, err)
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	got, err := h.works.Get(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, got, err)
}

func (h handler) cancel(w http.ResponseWriter, r *http.Request) {
	got, err := h.works.Cancel(r.Context(), r.PathValue("id"), r.Header.Get(principalHeader))
	respond(w, http.StatusOK, got, err)
}

func (h handler) change(do func(ctx context.Context, by string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := do(r.Context(), r.Header.Get(principalHeader)); err != nil {
			respond(w, 0, nil, err)
			return
		}
		h.status(w, r)
	}
}

// readText reads a body that holds a text into request, whose field text points at. It answers a
// request that is not valid itself, and returns false.
func readText(w http.ResponseWriter, r *http.Request, request any, text *string, usage string) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(request)
	if err == nil {
		if _, more := dec.Token(); !errors.Is(more, io.EOF) {
			err = errors.New("more than one value")
		}
	}
	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request is too large")
		return false
	}
	*text = strings.TrimSpace(*text)
	if err != nil || *text == "" {
		writeError(w, http.StatusBadRequest, "body must be "+usage)
		return false
	}
	return true
}

func (h handler) answer(w http.ResponseWriter, r *http.Request) {
	var req answerRequest
	if !readText(w, r, &req, &req.Answer, `{"answer": "..."}`) {
		return
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		writeError(w, http.StatusNotFound, "no such question")
		return
	}
	got, err := h.works.Answer(r.Context(), r.PathValue("id"), number, req.Answer, r.Header.Get(principalHeader))
	respond(w, http.StatusOK, got, err)
}

func (h handler) submit(w http.ResponseWriter, r *http.Request) {
	var req submitRequest
	if !readText(w, r, &req, &req.Issue, `{"issue": "..."}`) {
		return
	}
	if !req.Priority.Valid() {
		writeError(w, http.StatusBadRequest, "priority must be high, medium or low")
		return
	}
	if len(req.DependsOn) > maxDependencies {
		writeError(w, http.StatusBadRequest, "depends_on names more than "+strconv.Itoa(maxDependencies)+" pieces of work")
		return
	}
	key := r.Header.Get(keyHeader)
	if len(key) > maxKeyBytes {
		writeError(w, http.StatusBadRequest, keyHeader+" is too long")
		return
	}

	added, err := h.works.Submit(r.Context(), work.Submission{
		Issue: req.Issue, Key: key, By: r.Header.Get(principalHeader), Priority: req.Priority, DependsOn: req.DependsOn,
	})
	if err == nil {
		// The caller has just sent it.
		added.Issue = ""
		w.Header().Set("Location", "/works/"+added.ID)
	}
	respond(w, http.StatusAccepted, added, err)
}

// respond writes the answer, or what the error means to the caller.
func respond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case err == nil:
		writeJSON(w, status, body)
	case errors.Is(err, work.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, work.ErrNoDependency):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, work.ErrEnded), errors.Is(err, work.ErrNoQuestion):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, work.ErrFull):
		writeError(w, http.StatusTooManyRequests, err.Error())
	default:
		// The reason is in the log only: it may name the database.
		slog.Error("the request failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, work.ErrUnavailable.Error())
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Warn("write response", "error", err)
	}
}
