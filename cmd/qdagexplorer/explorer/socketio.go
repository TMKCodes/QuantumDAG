package explorer

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// The old explorer and other sites use the Socket.IO server of the Python stack, so this speaks enough of Engine.IO 4
// and Socket.IO 5 for its clients: polling, WebSocket, and changing from the one to the other.

const (
	socketPingInterval = 25 * time.Second
	socketPingTimeout  = 20 * time.Second
	socketWriteTimeout = 10 * time.Second
	socketPollTimeout  = 30 * time.Second
	// maxSocketQueue bounds the packets that wait for a client. One that does not fetch them is dropped.
	maxSocketQueue    = 300
	maxSocketSessions = 20_000
	maxSocketPayload  = 100_000
	packetSeparator   = "\x1e"
)

// Rooms a client can join, and how often each is told the news. Blocks come when there is one.
var socketRooms = map[string]int{"blocks": 0, "coinsupply": 1, "blockdag": 5, "bluescore": 5}

// newBlockJSON is the "new-block" event, with 64 bit numbers as text like the node's JSON has them.
type newBlockJSON struct {
	Hash         string           `json:"block_hash"`
	Difficulty   float64          `json:"difficulty"`
	BlueScore    string           `json:"blueScore"`
	Timestamp    string           `json:"timestamp"`
	TxCount      int              `json:"txCount"`
	Transactions []newBlockTxJSON `json:"txs"`
}

type newBlockTxJSON struct {
	ID      string      `json:"txId"`
	Outputs [][2]string `json:"outputs"` // address and amount
}

func lastOf[T any](list []T, count int) []T { return list[max(0, len(list)-count):] }

func (e *Explorer) announceNewBlock(block *fullBlock, summary *blockSummaryJSON) {
	const shown = 20
	event := &newBlockJSON{
		Hash: summary.Hash, Difficulty: summary.Difficulty, BlueScore: strconv.FormatUint(summary.BlueScore, 10),
		Timestamp: strconv.FormatInt(summary.Timestamp, 10), TxCount: summary.TxCount, Transactions: []newBlockTxJSON{},
	}
	ids := lastOf(block.record.TransactionIDs, shown)
	for i, transaction := range lastOf(block.transactions, shown) {
		rendered := newBlockTxJSON{ID: ids[i].String(), Outputs: [][2]string{}}
		for _, output := range lastOf(transaction.Outputs, shown) {
			address, _ := e.addressOf(output.ScriptPublicKey)
			rendered.Outputs = append(rendered.Outputs, [2]string{address, strconv.FormatUint(output.Value, 10)})
		}
		event.Transactions = append(event.Transactions, rendered)
	}

	e.lastBlocksMutex.Lock()
	e.lastBlocks = lastOf(append(e.lastBlocks, event), recentBlocks)
	e.lastBlocksMutex.Unlock()
	e.sockets.emit("blocks", "new-block", event)
}

type socketServer struct {
	explorer *Explorer
	upgrader websocket.Server

	mutex    sync.Mutex
	sessions map[string]*socketSession

	news roomNews
}

// roomNews keeps what the rooms were told last, so that joining one does not ask the node each time.
type roomNews struct {
	mutex  sync.Mutex
	values map[string]any
	at     map[string]time.Time
}

type socketSession struct {
	id string

	mutex     sync.Mutex
	queue     []string
	wake      chan struct{} // has a value when there is something in queue
	closed    chan struct{}
	isClosed  bool
	upgrading bool
	upgraded  bool
	polling   bool
	joined    bool // to the main namespace
	rooms     map[string]bool
	lastHeard time.Time
	lastPing  time.Time
}

func newSocketServer(e *Explorer) *socketServer {
	s := &socketServer{
		explorer: e, sessions: make(map[string]*socketSession),
		news: roomNews{values: make(map[string]any), at: make(map[string]time.Time)},
	}
	s.upgrader = websocket.Server{
		// The API is for every site, and there is nothing in it that is somebody's own
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler:   s.serveWebSocket,
	}
	return s
}

func (s *socketServer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	refuse := func(code int, message string) {
		body, _ := json.Marshal(map[string]any{"code": code, "message": message})
		writeBody(writer, request, http.StatusBadRequest, "application/json", body)
	}
	if query.Get("EIO") != "4" {
		refuse(5, "Unsupported protocol version")
		return
	}
	id := query.Get("sid")
	switch query.Get("transport") {
	case "websocket":
		if id != "" && s.session(id) == nil {
			refuse(1, "Session ID unknown")
			return
		}
		s.upgrader.ServeHTTP(writer, request)
		return
	case "polling":
	default:
		refuse(0, "Transport unknown")
		return
	}

	writer.Header().Set("Cache-Control", "no-store")
	if id == "" {
		if request.Method != http.MethodGet {
			refuse(2, "Bad handshake method")
			return
		}
		session := s.open()
		if session == nil {
			http.Error(writer, "Too many connections", http.StatusServiceUnavailable)
			return
		}
		writeBody(writer, request, http.StatusOK, "text/plain; charset=UTF-8", []byte(session.handshake(true)))
		return
	}
	session := s.session(id)
	if session == nil {
		refuse(1, "Session ID unknown")
		return
	}
	switch request.Method {
	case http.MethodGet:
		packets, ok := session.poll(request.Context())
		if !ok {
			s.close(session)
			refuse(3, "Bad request")
			return
		}
		writeBody(writer, request, http.StatusOK, "text/plain; charset=UTF-8", []byte(strings.Join(packets, packetSeparator)))
	case http.MethodPost:
		body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, maxSocketPayload))
		if err != nil {
			s.close(session)
			refuse(3, "Bad request")
			return
		}
		for _, packet := range strings.Split(string(body), packetSeparator) {
			s.receive(session, packet)
		}
		writeBody(writer, request, http.StatusOK, "text/html", []byte("ok"))
	default:
		refuse(3, "Bad request")
	}
}

func (s *socketServer) open() *socketSession {
	random := make([]byte, 15)
	_, _ = rand.Read(random)
	now := time.Now()
	session := &socketSession{
		id: base64.RawURLEncoding.EncodeToString(random), wake: make(chan struct{}, 1), closed: make(chan struct{}),
		rooms: make(map[string]bool), lastHeard: now, lastPing: now,
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if len(s.sessions) >= maxSocketSessions {
		return nil
	}
	s.sessions[session.id] = session
	return session
}

func (s *socketServer) session(id string) *socketSession {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.sessions[id]
}

func (s *socketServer) all() []*socketSession {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	sessions := make([]*socketSession, 0, len(s.sessions))
	for _, session := range s.sessions {
		sessions = append(sessions, session)
	}
	return sessions
}

func (s *socketServer) close(session *socketSession) {
	s.mutex.Lock()
	delete(s.sessions, session.id)
	s.mutex.Unlock()

	session.mutex.Lock()
	defer session.mutex.Unlock()
	if !session.isClosed {
		session.isClosed = true
		close(session.closed)
	}
}

// send queues a packet, and closes a session that has too many waiting.
func (s *socketServer) send(session *socketSession, packet string) {
	session.mutex.Lock()
	isFull := len(session.queue) >= maxSocketQueue
	if !isFull {
		session.queue = append(session.queue, packet)
	}
	session.mutex.Unlock()
	if isFull {
		s.close(session)
		return
	}
	select {
	case session.wake <- struct{}{}:
	default:
	}
}

func (session *socketSession) handshake(canUpgrade bool) string {
	upgrades := []string{}
	if canUpgrade {
		upgrades = append(upgrades, "websocket")
	}
	body, _ := json.Marshal(map[string]any{
		"sid": session.id, "upgrades": upgrades, "pingInterval": socketPingInterval.Milliseconds(),
		"pingTimeout": socketPingTimeout.Milliseconds(), "maxPayload": maxSocketPayload,
	})
	return "0" + string(body)
}

func (session *socketSession) take() []string {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	packets := session.queue
	session.queue = nil
	return packets
}

// poll waits for packets. It is not ok to poll twice at a time, or after the change to a WebSocket.
func (session *socketSession) poll(ctx context.Context) (packets []string, ok bool) {
	session.mutex.Lock()
	if session.polling || session.upgraded {
		session.mutex.Unlock()
		return nil, false
	}
	session.polling = true
	session.mutex.Unlock()
	defer func() {
		session.mutex.Lock()
		session.polling = false
		session.mutex.Unlock()
	}()

	timeout := time.NewTimer(socketPollTimeout)
	defer timeout.Stop()
	// A client that changes to a WebSocket waits for its last poll to return
	upgradeCheck := time.NewTicker(100 * time.Millisecond)
	defer upgradeCheck.Stop()
	for {
		if packets := session.take(); len(packets) > 0 {
			return packets, true
		}
		select {
		case <-session.wake:
		case <-session.closed:
			return []string{"1"}, true
		case <-ctx.Done():
			return nil, true
		case <-timeout.C:
			return []string{"6"}, true
		case <-upgradeCheck.C:
			session.mutex.Lock()
			upgrading := session.upgrading
			session.mutex.Unlock()
			if upgrading {
				return []string{"6"}, true
			}
		}
	}
}

func (s *socketServer) serveWebSocket(connection *websocket.Conn) {
	defer connection.Close()
	connection.MaxPayloadBytes = maxSocketPayload
	receive := func(timeout time.Duration) (string, error) {
		var packet string
		_ = connection.SetReadDeadline(time.Now().Add(timeout))
		err := websocket.Message.Receive(connection, &packet)
		return packet, err
	}
	send := func(packet string) error {
		_ = connection.SetWriteDeadline(time.Now().Add(socketWriteTimeout))
		return websocket.Message.Send(connection, packet)
	}

	var session *socketSession
	if id := connection.Request().URL.Query().Get("sid"); id == "" {
		session = s.open()
		if session == nil || send(session.handshake(false)) != nil {
			if session != nil {
				s.close(session)
			}
			return
		}
		session.mutex.Lock()
		session.upgraded = true
		session.mutex.Unlock()
	} else {
		session = s.session(id)
		if session == nil || !s.upgrade(session, receive, send) {
			return // The client goes on polling
		}
	}
	defer s.close(session)

	spawn("socketServer.write", func() {
		defer connection.Close()
		for {
			for _, packet := range session.take() {
				if send(packet) != nil {
					return
				}
			}
			select {
			case <-session.wake:
			case <-session.closed:
				return
			case <-s.explorer.ctx.Done():
				return
			}
		}
	})
	for {
		packet, err := receive(socketPingInterval + socketPingTimeout)
		if err != nil {
			return
		}
		s.receive(session, packet)
	}
}

// upgrade tests the WebSocket with the client and takes it instead of polling when both say so.
func (s *socketServer) upgrade(session *socketSession, receive func(time.Duration) (string, error), send func(string) error) bool {
	setUpgrading := func(value bool) bool {
		session.mutex.Lock()
		defer session.mutex.Unlock()
		if value && (session.upgrading || session.upgraded) {
			return false
		}
		session.upgrading = value
		return true
	}
	if packet, err := receive(socketWriteTimeout); err != nil || packet != "2probe" || !setUpgrading(true) {
		return false
	}
	defer setUpgrading(false)
	if send("3probe") != nil {
		return false
	}
	if packet, err := receive(socketWriteTimeout); err != nil || packet != "5" {
		return false
	}
	session.mutex.Lock()
	session.upgraded = true
	session.mutex.Unlock()
	return true
}

// receive handles an Engine.IO packet: a digit for its type and the rest.
func (s *socketServer) receive(session *socketSession, packet string) {
	session.mutex.Lock()
	session.lastHeard = time.Now()
	session.mutex.Unlock()
	if packet == "" {
		return
	}
	switch packet[0] {
	case '1':
		s.close(session)
	case '2':
		s.send(session, "3"+packet[1:])
	case '4':
		s.receiveMessage(session, packet[1:])
	}
}

// receiveMessage handles a Socket.IO packet: a digit for its type, a namespace unless it is the main one, an ID when
// it is to be acknowledged, and JSON.
func (s *socketServer) receiveMessage(session *socketSession, message string) {
	if message == "" {
		return
	}
	kind, rest := message[0], message[1:]
	if strings.HasPrefix(rest, "/") {
		namespace, after, _ := strings.Cut(rest, ",")
		if namespace != "/" {
			if kind == '0' {
				s.send(session, "44"+namespace+`,{"message":"Unable to connect"}`)
			}
			return
		}
		rest = after
	}
	session.mutex.Lock()
	joined := session.joined
	if kind == '0' {
		session.joined = true
	}
	session.mutex.Unlock()

	switch {
	case kind == '0' && !joined:
		s.send(session, `40{"sid":"`+session.id+`"}`)
	case kind == '1':
		s.close(session)
	case kind == '2' && joined:
		start := strings.IndexByte(rest, '[')
		if start < 0 {
			return
		}
		var event []json.RawMessage
		var name string
		if json.Unmarshal([]byte(rest[start:]), &event) != nil || len(event) == 0 || json.Unmarshal(event[0], &name) != nil {
			return
		}
		if start > 0 {
			if _, err := strconv.ParseUint(rest[:start], 10, 64); err != nil {
				return
			}
			s.send(session, "43"+rest[:start]+"[]")
		}
		s.handleEvent(session, name, event[1:])
	}
}

func (s *socketServer) handleEvent(session *socketSession, name string, arguments []json.RawMessage) {
	switch name {
	case "last-blocks":
		s.explorer.lastBlocksMutex.Lock()
		blocks := append([]*newBlockJSON{}, s.explorer.lastBlocks...)
		s.explorer.lastBlocksMutex.Unlock()
		s.send(session, eventPacket("last-blocks", blocks))
	case "join-room":
		var room string
		if len(arguments) == 0 || json.Unmarshal(arguments[0], &room) != nil {
			return
		}
		seconds, exists := socketRooms[room]
		if !exists {
			return
		}
		session.mutex.Lock()
		session.rooms[room] = true
		session.mutex.Unlock()
		if seconds > 0 {
			if value := s.newsOf(room, time.Duration(seconds)*time.Second); value != nil {
				s.send(session, eventPacket(room, value))
			}
		}
	}
}

func eventPacket(name string, value any) string {
	data, err := json.Marshal([]any{name, value})
	if err != nil {
		log.Errorf("Cannot send %s: %s", name, err)
		return "6"
	}
	return "42" + string(data)
}

// emit sends an event to everybody in a room.
func (s *socketServer) emit(room, name string, value any) {
	members := s.members(room)
	if len(members) == 0 {
		return
	}
	packet := eventPacket(name, value)
	for _, session := range members {
		s.send(session, packet)
	}
}

func (s *socketServer) members(room string) []*socketSession {
	var members []*socketSession
	for _, session := range s.all() {
		session.mutex.Lock()
		isMember := session.rooms[room]
		session.mutex.Unlock()
		if isMember {
			members = append(members, session)
		}
	}
	return members
}

// newsOf returns what there is to tell a room, at most maxAge old, or nil when it cannot be had.
func (s *socketServer) newsOf(room string, maxAge time.Duration) any {
	s.news.mutex.Lock()
	defer s.news.mutex.Unlock()
	if time.Since(s.news.at[room]) < maxAge {
		return s.news.values[room]
	}
	var value any
	var err error
	switch room {
	case "coinsupply":
		view := s.explorer.store.View()
		defer view.Close()
		value, err = s.explorer.renderCoinSupply(view)
	case "blockdag":
		value, err = s.explorer.renderDAGInfo(s.explorer.ctx)
	case "bluescore":
		var info *dagInfoJSON
		if info, err = s.explorer.renderDAGInfo(s.explorer.ctx); err == nil {
			value = map[string]string{"blueScore": info.BlueScore}
		}
	}
	if err != nil {
		value = nil
	}
	// Also when it failed, so that the node is not asked again by everybody who joins
	s.news.values[room], s.news.at[room] = value, time.Now()
	return value
}

// tick runs once a second. It keeps connections alive, drops the silent ones and tells the rooms their news.
func (s *socketServer) tick(second int) {
	now := time.Now()
	for _, session := range s.all() {
		session.mutex.Lock()
		isGone := now.Sub(session.lastHeard) > socketPingInterval+socketPingTimeout
		isPingDue := now.Sub(session.lastPing) >= socketPingInterval
		if isPingDue {
			session.lastPing = now
		}
		session.mutex.Unlock()
		if isGone {
			s.close(session)
		} else if isPingDue {
			s.send(session, "2")
		}
	}
	for room, seconds := range socketRooms {
		if seconds == 0 || second%seconds != 0 || len(s.members(room)) == 0 {
			continue
		}
		if value := s.newsOf(room, 500*time.Millisecond); value != nil {
			s.emit(room, room, value)
		}
	}
}
