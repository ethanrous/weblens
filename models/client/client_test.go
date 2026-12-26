package client_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ethanrous/weblens/models/client"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/gorilla/websocket"
	"github.com/posener/wstest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockWsHandler struct {
	upgrader         websocket.Upgrader
	Done             chan struct{}
	m                sync.Mutex
	messagesReceived []websocket_mod.WsResponseInfo
}

func (s *mockWsHandler) MessagesReceived() []websocket_mod.WsResponseInfo {
	s.m.Lock()
	defer s.m.Unlock()

	return s.messagesReceived
}

func (s *mockWsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Done = make(chan struct{})
	defer close(s.Done)

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	for {
		var msg websocket_mod.WsResponseInfo

		err := conn.ReadJSON(&msg)
		if err != nil {
			break
		}

		s.m.Lock()
		s.messagesReceived = append(s.messagesReceived, msg)
		s.m.Unlock()
	}
}

func createMockConnection() (*websocket.Conn, *mockWsHandler) {
	h := &mockWsHandler{}
	d := wstest.NewDialer(h)

	conn, _, err := d.Dial("ws://whatever/ws", nil)
	if err != nil {
		panic(err)
	}

	return conn, h
}

func TestNewClient(t *testing.T) {
	t.Parallel()

	t.Run("creates client for user", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)

		assert.NotNil(t, c)
		assert.True(t, c.IsOpen())
		assert.NotEmpty(t, c.GetClientID())
		assert.Equal(t, user, c.GetUser())
		assert.Nil(t, c.GetInstance())

		_ = c.Disconnect()
	})

	t.Run("creates client for tower instance", func(t *testing.T) {
		conn, _ := createMockConnection()
		tower := &tower_model.Instance{Name: "test-tower", TowerID: "tower-123"}

		c := client.NewClient(context.Background(), conn, tower)

		assert.NotNil(t, c)
		assert.True(t, c.IsOpen())
		assert.NotEmpty(t, c.GetClientID())
		assert.Equal(t, tower, c.GetInstance())
		assert.Nil(t, c.GetUser())

		_ = c.Disconnect()
	})
}

func TestGetShortID(t *testing.T) {
	t.Parallel()

	t.Run("returns last 8 characters of UUID", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		defer c.Disconnect() //nolint:errcheck

		fullID := c.GetClientID()
		shortID := c.GetShortID()

		// UUID format is xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx (36 chars)
		// ShortID returns the last 8 characters (starting at index 28)
		assert.Len(t, shortID, 8)
		assert.Equal(t, fullID[28:], shortID)
	})
}

func TestSend(t *testing.T) {
	t.Parallel()

	t.Run("send message to connected client", func(t *testing.T) {
		conn, handler := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		defer c.Disconnect() //nolint:errcheck

		msg := websocket_mod.WsResponseInfo{
			EventTag:     websocket_mod.FileUpdatedEvent,
			SubscribeKey: "test-key",
		}

		err := c.Send(msg)
		require.NoError(t, err)

		// Wait for message to be received
		assert.Eventually(t, func() bool {
			return len(handler.MessagesReceived()) > 0
		}, 2*time.Second, 50*time.Millisecond)

		received := handler.MessagesReceived()[0]
		assert.Equal(t, websocket_mod.FileUpdatedEvent, received.EventTag)
		assert.Equal(t, "test-key", received.SubscribeKey)
		assert.NotZero(t, received.SentTime)
	})

	t.Run("send fails when the peer does not read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			conn, _, err := wstest.NewDialer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = (&websocket.Upgrader{}).Upgrade(w, r, nil)
			})).Dial("ws://whatever/ws", nil)
			require.NoError(t, err)

			c := client.NewClient(t.Context(), conn, &user_model.User{Username: "testuser"})
			assert.Error(t, c.Send(websocket_mod.WsResponseInfo{EventTag: websocket_mod.FileUpdatedEvent}))
		})
	})

	t.Run("send fails on closed client", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		err := c.Disconnect()
		require.NoError(t, err)

		msg := websocket_mod.WsResponseInfo{
			EventTag: websocket_mod.FileUpdatedEvent,
		}

		err = c.Send(msg)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "closed client")
	})

	t.Run("send preserves existing SentTime", func(t *testing.T) {
		conn, handler := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		defer c.Disconnect() //nolint:errcheck

		customTime := int64(1234567890)
		msg := websocket_mod.WsResponseInfo{
			EventTag: websocket_mod.FileUpdatedEvent,
			SentTime: customTime,
		}

		err := c.Send(msg)
		require.NoError(t, err)

		assert.Eventually(t, func() bool {
			return len(handler.MessagesReceived()) > 0
		}, 2*time.Second, 50*time.Millisecond)

		received := handler.MessagesReceived()[0]
		assert.Equal(t, customTime, received.SentTime)
	})
}

func TestReadOne(t *testing.T) {
	t.Parallel()

	t.Run("read fails on closed client", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		err := c.Disconnect()
		require.NoError(t, err)

		_, _, err = c.ReadOne()
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is closed")
	})
}

func TestDisconnect(t *testing.T) {
	t.Parallel()

	t.Run("disconnect closes connection and sets inactive", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		assert.True(t, c.IsOpen())

		err := c.Disconnect()
		require.NoError(t, err)

		assert.False(t, c.IsOpen())
	})

	t.Run("disconnect is idempotent", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)

		err := c.Disconnect()
		require.NoError(t, err)

		// Second disconnect should not error
		err = c.Disconnect()
		assert.NoError(t, err)
		assert.False(t, c.IsOpen())
	})
}

func TestLog(t *testing.T) {
	t.Parallel()

	t.Run("returns non-nil logger", func(t *testing.T) {
		conn, _ := createMockConnection()
		user := &user_model.User{Username: "testuser"}

		c := client.NewClient(context.Background(), conn, user)
		defer c.Disconnect() //nolint:errcheck

		logger := c.Log()
		assert.NotNil(t, logger)
	})
}
