package meeting

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// RedisStore stores meetings and participant membership in Redis.
type RedisStore struct {
	client *redis.Client
	ttl    time.Duration
}

func NewRedisStore(addr, password string, db int, ttl time.Duration) (*RedisStore, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("ping redis: %w", err)
	}

	return &RedisStore{client: client, ttl: ttl}, nil
}

func (s *RedisStore) CreateMeeting(ctx context.Context, createdBy string) (Meeting, error) {
	createdAt := time.Now().UTC()

	for range 5 {
		id := generateMeetingID()
		meetingKey := s.meetingKey(id)

		inserted, err := s.client.HSetNX(ctx, meetingKey, "id", id).Result()
		if err != nil {
			return Meeting{}, fmt.Errorf("reserve meeting id: %w", err)
		}
		if !inserted {
			continue
		}

		pipe := s.client.TxPipeline()
		pipe.HSet(ctx, meetingKey, map[string]any{
			"id":         id,
			"created_at": createdAt.Format(time.RFC3339Nano),
			"created_by": strings.TrimSpace(createdBy),
		})
		pipe.Expire(ctx, meetingKey, s.ttl)
		pipe.Expire(ctx, s.peerSetKey(id), s.ttl)
		pipe.Expire(ctx, s.peerNameKey(id), s.ttl)

		if _, err := pipe.Exec(ctx); err != nil {
			return Meeting{}, fmt.Errorf("create meeting: %w", err)
		}

		return Meeting{ID: id, CreatedAt: createdAt, CreatedBy: createdBy}, nil
	}

	return Meeting{}, fmt.Errorf("could not allocate unique meeting id")
}

func (s *RedisStore) MeetingExists(ctx context.Context, meetingID string) (bool, error) {
	exists, err := s.client.Exists(ctx, s.meetingKey(meetingID)).Result()
	if err != nil {
		return false, fmt.Errorf("check meeting existence: %w", err)
	}
	return exists > 0, nil
}

func (s *RedisStore) AddPeer(ctx context.Context, meetingID string, peer Peer) error {
	exists, err := s.MeetingExists(ctx, meetingID)
	if err != nil {
		return err
	}
	if !exists {
		return ErrMeetingNotFound
	}

	pipe := s.client.TxPipeline()
	pipe.SAdd(ctx, s.peerSetKey(meetingID), peer.ID)
	pipe.HSet(ctx, s.peerNameKey(meetingID), peer.ID, peer.Name)
	pipe.Expire(ctx, s.meetingKey(meetingID), s.ttl)
	pipe.Expire(ctx, s.peerSetKey(meetingID), s.ttl)
	pipe.Expire(ctx, s.peerNameKey(meetingID), s.ttl)

	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("add peer: %w", err)
	}
	return nil
}

func (s *RedisStore) RemovePeer(ctx context.Context, meetingID, peerID string) error {
	pipe := s.client.TxPipeline()
	pipe.SRem(ctx, s.peerSetKey(meetingID), peerID)
	pipe.HDel(ctx, s.peerNameKey(meetingID), peerID)
	pipe.Expire(ctx, s.meetingKey(meetingID), s.ttl)
	pipe.Expire(ctx, s.peerSetKey(meetingID), s.ttl)
	pipe.Expire(ctx, s.peerNameKey(meetingID), s.ttl)

	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("remove peer: %w", err)
	}
	return nil
}

func (s *RedisStore) ListPeers(ctx context.Context, meetingID string) ([]Peer, error) {
	ids, err := s.client.SMembers(ctx, s.peerSetKey(meetingID)).Result()
	if err != nil {
		return nil, fmt.Errorf("list peer ids: %w", err)
	}
	if len(ids) == 0 {
		return []Peer{}, nil
	}

	names, err := s.client.HMGet(ctx, s.peerNameKey(meetingID), ids...).Result()
	if err != nil {
		return nil, fmt.Errorf("list peer names: %w", err)
	}

	peers := make([]Peer, 0, len(ids))
	for i, id := range ids {
		name := ""
		if i < len(names) && names[i] != nil {
			name = fmt.Sprint(names[i])
		}
		peers = append(peers, Peer{ID: id, Name: name})
	}

	sort.Slice(peers, func(i, j int) bool {
		return peers[i].ID < peers[j].ID
	})

	return peers, nil
}

func (s *RedisStore) Close() error {
	return s.client.Close()
}

func (s *RedisStore) meetingKey(meetingID string) string {
	return fmt.Sprintf("meeting:%s", meetingID)
}

func (s *RedisStore) peerSetKey(meetingID string) string {
	return fmt.Sprintf("meeting:%s:peers", meetingID)
}

func (s *RedisStore) peerNameKey(meetingID string) string {
	return fmt.Sprintf("meeting:%s:peer-names", meetingID)
}

func generateMeetingID() string {
	id := strings.ReplaceAll(uuid.NewString(), "-", "")
	return strings.ToUpper(id[:8])
}
