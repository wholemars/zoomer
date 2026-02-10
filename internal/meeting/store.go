package meeting

import (
	"context"
	"errors"
	"time"
)

var ErrMeetingNotFound = errors.New("meeting not found")

// Meeting is a user-created conference room.
type Meeting struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
}

// Peer represents a connected meeting participant.
type Peer struct {
	ID   string `json:"peerId"`
	Name string `json:"name"`
}

// Store persists meetings and currently known participants.
type Store interface {
	CreateMeeting(ctx context.Context, createdBy string) (Meeting, error)
	MeetingExists(ctx context.Context, meetingID string) (bool, error)
	AddPeer(ctx context.Context, meetingID string, peer Peer) error
	RemovePeer(ctx context.Context, meetingID, peerID string) error
	ListPeers(ctx context.Context, meetingID string) ([]Peer, error)
	Close() error
}
