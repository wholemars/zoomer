package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/zoomer/zoomer/internal/config"
	"github.com/zoomer/zoomer/internal/meeting"
	"github.com/zoomer/zoomer/internal/signal"
)

type Server struct {
	config config.Config
	store  meeting.Store
	hub    *signal.Hub
	logger *slog.Logger
}

type createMeetingRequest struct {
	Name string `json:"name"`
}

type createMeetingResponse struct {
	MeetingID string    `json:"meetingId"`
	JoinURL   string    `json:"joinUrl"`
	CreatedAt time.Time `json:"createdAt"`
}

type meetingStatusResponse struct {
	MeetingID   string         `json:"meetingId"`
	Exists      bool           `json:"exists"`
	ActivePeers []meeting.Peer `json:"activePeers"`
}

func NewHandler(cfg config.Config, store meeting.Store, hub *signal.Hub, logger *slog.Logger) http.Handler {
	server := &Server{config: cfg, store: store, hub: hub, logger: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.handleHealthz)
	mux.HandleFunc("POST /api/v1/meetings", server.handleCreateMeeting)
	mux.HandleFunc("GET /api/v1/meetings/", server.handleMeetingStatus)
	mux.HandleFunc("GET /api/v1/ws", server.handleWS)

	// Browser client is a static app served from /web.
	mux.Handle("/", http.FileServer(http.Dir("web")))

	return withCORS(withRequestLogging(mux, logger))
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleCreateMeeting(w http.ResponseWriter, r *http.Request) {
	var req createMeetingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}

	meetingName := strings.TrimSpace(req.Name)
	createdMeeting, err := s.store.CreateMeeting(r.Context(), meetingName)
	if err != nil {
		s.logger.Error("create meeting failed", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to create meeting")
		return
	}

	joinURL := fmt.Sprintf("%s/?meeting=%s", s.config.PublicBaseURL, url.QueryEscape(createdMeeting.ID))
	writeJSON(w, http.StatusCreated, createMeetingResponse{
		MeetingID: createdMeeting.ID,
		JoinURL:   joinURL,
		CreatedAt: createdMeeting.CreatedAt,
	})
}

func (s *Server) handleMeetingStatus(w http.ResponseWriter, r *http.Request) {
	meetingID := strings.TrimPrefix(r.URL.Path, "/api/v1/meetings/")
	meetingID = strings.TrimSpace(meetingID)
	if meetingID == "" {
		writeError(w, http.StatusBadRequest, "meeting id is required")
		return
	}

	exists, err := s.store.MeetingExists(r.Context(), meetingID)
	if err != nil {
		s.logger.Error("meeting status failed", "meetingId", meetingID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query meeting")
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "meeting not found")
		return
	}

	peers, err := s.store.ListPeers(r.Context(), meetingID)
	if err != nil {
		s.logger.Error("list peers failed", "meetingId", meetingID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load peers")
		return
	}

	writeJSON(w, http.StatusOK, meetingStatusResponse{MeetingID: meetingID, Exists: true, ActivePeers: peers})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	s.hub.ServeWS(w, r)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func withRequestLogging(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		logger.Info("request handled", "method", r.Method, "path", r.URL.Path, "duration", time.Since(started))
	})
}
