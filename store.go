package main

// Persistence. Scores, the hand-by-hand history, notes, seat assignments and an
// archive of every finished game are kept in one small JSON file, so a server
// restart (or a power cut) does not lose the game.
//
// What is saved: everything that happens between hands. A hand that is being
// played when the server stops is not saved: after a restart the table is back
// in the lobby with the scores and history intact, and "deal" starts that hand
// again with the same dealer. Players' phones rejoin their seats by themselves
// because the seat tokens are saved too.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	storeVersion  = 1
	maxNoteRunes  = 1000
	maxNotesGame  = 100
	statusPlaying = "playing"   // the game in progress
	statusDone    = "finished"  // somebody reached the target score
	statusAbandon = "abandoned" // the table was reset before anyone won
)

// Note is a line the scorekeeper wrote about a finished game.
type Note struct {
	ID     int       `json:"id"`
	Text   string    `json:"text"`
	Author string    `json:"author"`
	Seat   int       `json:"seat"`
	At     time.Time `json:"at"`
}

// SavedGame is one game of Queens: the scores hand by hand, plus the notes.
type SavedGame struct {
	ID       string       `json:"id"`
	Status   string       `json:"status"`
	Started  time.Time    `json:"started"`
	Ended    *time.Time   `json:"ended,omitempty"`
	Players  int          `json:"players"`
	Target   int          `json:"target"`
	Names    []string     `json:"names"`  // seat names, as they were
	Winner   int          `json:"winner"` // winning team, -1 until there is one
	Hands    []HandResult `json:"hands"`
	Notes    []Note       `json:"notes"`
	NextNote int          `json:"nextNote"`
}

// GameSummary is a row in the list of past games.
type GameSummary struct {
	ID      string     `json:"id"`
	Status  string     `json:"status"`
	Started time.Time  `json:"started"`
	Ended   *time.Time `json:"ended,omitempty"`
	Players int        `json:"players"`
	Target  int        `json:"target"`
	Names   []string   `json:"names"`
	Scores  [2]int     `json:"scores"`
	Winner  int        `json:"winner"`
	Hands   int        `json:"hands"`
	Notes   int        `json:"notes"`
}

func (s *SavedGame) summary() GameSummary {
	sum := GameSummary{ID: s.ID, Status: s.Status, Started: s.Started, Ended: s.Ended, Players: s.Players,
		Target: s.Target, Names: s.Names, Winner: s.Winner, Hands: len(s.Hands), Notes: len(s.Notes)}
	if n := len(s.Hands); n > 0 {
		sum.Scores = [2]int{s.Hands[n-1].Teams[0].Total, s.Hands[n-1].Teams[1].Total}
	}
	return sum
}

type savedSeat struct {
	Seat  int    `json:"seat"`
	Name  string `json:"name"`
	Token string `json:"token,omitempty"`
	Bot   bool   `json:"bot,omitempty"`
}

// diskData is the whole file.
type diskData struct {
	Version int          `json:"version"`
	Players int          `json:"players"`
	Seats   []savedSeat  `json:"seats"`
	Current *SavedGame   `json:"current,omitempty"` // the game in progress (once a hand has been played)
	Games   []*SavedGame `json:"games"`             // finished and abandoned games, oldest first
}

// Store writes diskData to a file, atomically: a crash in the middle of a save
// leaves the previous version in place.
type Store struct {
	path string
	last []byte // what is on disk now, to skip saves that would change nothing
}

func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return &Store{path: path}, nil
}

// Load reads the file. A missing file is an empty store; an unreadable one is set
// aside (so it can be looked at) and treated as empty rather than stopping the game.
func (s *Store) Load() (*diskData, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return &diskData{Version: storeVersion}, nil
	}
	if err != nil {
		return nil, err
	}
	var d diskData
	if err := json.Unmarshal(b, &d); err != nil || d.Version > storeVersion {
		bad := fmt.Sprintf("%s.unreadable-%s", s.path, time.Now().Format("20060102-150405"))
		if rerr := os.Rename(s.path, bad); rerr != nil {
			return nil, fmt.Errorf("%s is unreadable (%v) and could not be moved aside: %v", s.path, err, rerr)
		}
		log.Printf("store: %s could not be read (%v); moved to %s and starting fresh", s.path, err, bad)
		return &diskData{Version: storeVersion}, nil
	}
	s.last = b
	return &d, nil
}

// Save writes d unless it is identical to what is already on disk.
func (s *Store) Save(d *diskData) error {
	d.Version = storeVersion
	b, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return err
	}
	if bytes.Equal(b, s.last) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".queens-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op once renamed
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil { // the file holds seat tokens
		return err
	}
	if err := os.Rename(name, s.path); err != nil {
		return err
	}
	s.last = b
	return nil
}

// ---------------------------------------------------------------- hub side

func newGameID() string { return time.Now().UTC().Format("20060102-150405") + "-" + newToken()[:6] }

func (h *Hub) newRecordLocked() {
	h.cur = &SavedGame{ID: newGameID(), Status: statusPlaying, Started: time.Now().UTC(), Winner: -1, Notes: []Note{}, Hands: []HandResult{}}
}

// EnablePersistence loads the saved state from path, then keeps the file up to date.
// playersForced is true when -players was given explicitly on the command line.
func (h *Hub) EnablePersistence(path string, playersForced bool) error {
	st, err := OpenStore(path)
	if err != nil {
		return err
	}
	d, err := st.Load()
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.store = st
	h.archive = d.Games
	if h.archive == nil {
		h.archive = []*SavedGame{}
	}
	players := d.Players
	if players != 4 && players != 6 {
		players = h.rules.Players
	}
	if d.Current != nil && len(d.Current.Hands) > 0 {
		// a game is under way: it decides the table size
		if d.Current.Players != h.rules.Players && playersForced {
			log.Printf("store: the saved game has %d players, so -players %d is ignored (use Reset table to abandon it)", d.Current.Players, h.rules.Players)
		}
		players = d.Current.Players
	} else if playersForced {
		players = h.rules.Players
	}
	h.rules.Players = players
	h.game = NewGame(h.rules)
	h.restoreSeatsLocked(d.Seats)
	if cur := d.Current; cur != nil && len(cur.Hands) > 0 {
		h.cur = cur
		if h.cur.Notes == nil {
			h.cur.Notes = []Note{}
		}
		g := h.game
		g.History = append([]HandResult{}, cur.Hands...)
		last := cur.Hands[len(cur.Hands)-1]
		g.HandNo, g.Dealer = last.HandNo, last.Dealer // StartHand moves the deal on to the next player
		g.Teams[0].Score, g.Teams[1].Score = last.Teams[0].Total, last.Teams[1].Total
		g.logf("Saved game restored: hand %d is next.", g.HandNo+1)
		log.Printf("store: restored the game in progress (%d hands played, %d-%d)", len(cur.Hands), g.Teams[0].Score, g.Teams[1].Score)
	} else {
		h.newRecordLocked()
	}
	h.syncNamesLocked()
	h.persistLocked()
	return nil
}

func (h *Hub) restoreSeatsLocked(saved []savedSeat) {
	n := h.game.PlayerCount()
	for _, s := range saved {
		if s.Seat < 0 || s.Seat >= n {
			continue
		}
		h.seats[s.Seat] = seatInfo{Taken: true, Name: s.Name, Token: s.Token, Bot: s.Bot}
	}
}

// snapshotLocked is what goes to disk. It also moves a game that has just been
// won into the archive.
func (h *Hub) snapshotLocked() *diskData {
	g := h.game
	if h.cur == nil {
		h.newRecordLocked()
	}
	cur := h.cur
	if cur.Status == statusPlaying { // a finished game is never touched again, except for its notes
		cur.Players, cur.Target = g.PlayerCount(), g.Rules.TargetScore
		cur.Names = append([]string{}, g.Names[:g.PlayerCount()]...)
		cur.Hands = append([]HandResult{}, g.History...)
		if g.Phase == PhaseGameOver && g.Result != nil && g.Result.GameWinner >= 0 {
			now := time.Now().UTC()
			cur.Status, cur.Ended, cur.Winner = statusDone, &now, g.Result.GameWinner
			h.archive = append(h.archive, cur) // from here on the archive entry is the one notes are added to
			log.Printf("store: game %s finished (%d hands)", cur.ID, len(cur.Hands))
		}
	}
	d := &diskData{Players: g.PlayerCount(), Games: h.archive, Seats: []savedSeat{}}
	if d.Games == nil {
		d.Games = []*SavedGame{}
	}
	for i := 0; i < g.PlayerCount(); i++ {
		if s := h.seats[i]; s.Taken {
			d.Seats = append(d.Seats, savedSeat{Seat: i, Name: s.Name, Token: s.Token, Bot: s.Bot})
		}
	}
	if cur.Status == statusPlaying && len(cur.Hands) > 0 {
		d.Current = cur
	}
	return d
}

// persistLocked saves if anything changed. Failures are logged, never fatal: the
// game carries on in memory.
func (h *Hub) persistLocked() {
	d := h.snapshotLocked() // also keeps the in-memory archive current when nothing is saved to disk
	if h.store == nil {
		return
	}
	if err := h.store.Save(d); err != nil {
		log.Printf("store: could not save: %v", err)
	}
}

// abandonCurrentLocked files a game that is being thrown away (the table was
// reset) so it still shows up in the history.
func (h *Hub) abandonCurrentLocked() {
	cur := h.cur
	if cur != nil && cur.Status == statusPlaying && len(h.game.History) > 0 {
		h.snapshotLocked() // bring names and hands up to date
		now := time.Now().UTC()
		cur.Status, cur.Ended = statusAbandon, &now
		h.archive = append(h.archive, cur)
	}
	h.newRecordLocked()
}

// ---------------------------------------------------------------- notes

// scorekeeperLocked is the seat allowed to write notes about the game that has
// just been won: the winning team's most recent dealer. If that player is a bot, the
// first human on the winning team takes over. -1 when nobody can.
func (h *Hub) scorekeeperLocked() int {
	g := h.game
	if g.Phase != PhaseGameOver || g.Result == nil || g.Result.GameWinner < 0 {
		return -1
	}
	team := g.Result.GameWinner
	human := func(seat int) bool { return h.seats[seat].Taken && !h.seats[seat].Bot }
	for i := len(g.History) - 1; i >= 0; i-- {
		if d := g.History[i].Dealer; teamOf(d) == team && human(d) {
			return d
		}
	}
	for s := 0; s < g.PlayerCount(); s++ {
		if teamOf(s) == team && human(s) {
			return s
		}
	}
	return -1
}

func cleanNote(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	r := []rune(strings.TrimSpace(s))
	if len(r) > maxNoteRunes {
		r = r[:maxNoteRunes]
	}
	return string(r)
}

func (h *Hub) addNoteLocked(c *Client, text string) error {
	if c.seat < 0 || c.seat != h.scorekeeperLocked() {
		return errors.New("only the winning team's most recent dealer can add notes")
	}
	text = cleanNote(text)
	if text == "" {
		return errors.New("write something first")
	}
	if len(h.cur.Notes) >= maxNotesGame {
		return fmt.Errorf("that is the limit of %d notes for one game", maxNotesGame)
	}
	h.snapshotLocked() // make sure this game is in the archive before notes are added
	h.cur.NextNote++
	h.cur.Notes = append(h.cur.Notes, Note{ID: h.cur.NextNote, Text: text, Author: h.seats[c.seat].Name, Seat: c.seat, At: time.Now().UTC()})
	return nil
}

func (h *Hub) deleteNoteLocked(c *Client, id int) error {
	if c.seat < 0 || c.seat != h.scorekeeperLocked() {
		return errors.New("only the winning team's most recent dealer can remove notes")
	}
	for i, n := range h.cur.Notes {
		if n.ID == id {
			h.cur.Notes = append(h.cur.Notes[:i:i], h.cur.Notes[i+1:]...)
			return nil
		}
	}
	return errors.New("that note is already gone")
}

// ---------------------------------------------------------------- history lookups

func (h *Hub) gamesLocked() []GameSummary {
	h.snapshotLocked() // the game being played is listed too, up to date
	out := []GameSummary{}
	if h.cur != nil && h.cur.Status == statusPlaying && len(h.cur.Hands) > 0 {
		out = append(out, h.cur.summary())
	}
	for i := len(h.archive) - 1; i >= 0; i-- { // newest first
		out = append(out, h.archive[i].summary())
	}
	return out
}

func (h *Hub) gameLocked(id string) *SavedGame {
	h.snapshotLocked()
	if h.cur != nil && h.cur.ID == id {
		return h.cur
	}
	for _, g := range h.archive {
		if g.ID == id {
			return g
		}
	}
	return nil
}
