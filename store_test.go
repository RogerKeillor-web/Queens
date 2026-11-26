package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// playHands lets the bots play n complete hands (or until the game is won).
func playHands(t *testing.T, h *Hub, n int) {
	t.Helper()
	g := h.game
	for i := 0; i < n && g.Phase != PhaseGameOver; i++ {
		if err := h.startHand(); err != nil {
			t.Fatal(err)
		}
		for turns := 0; g.Phase == PhasePlaying; turns++ {
			if turns > 800 {
				t.Fatal("hand did not finish")
			}
			botPlay(g, g.Turn)
		}
		h.persistLocked()
	}
}

func newPersistentHub(t *testing.T, path string, rules Rules) *Hub {
	t.Helper()
	h := NewHub(rules, 0)
	if err := h.EnablePersistence(path, false); err != nil {
		t.Fatal(err)
	}
	return h
}

func scoreFile(t *testing.T) string { return filepath.Join(t.TempDir(), "data", "queens.json") }

func TestScoresSurviveARestart(t *testing.T) {
	path := scoreFile(t)
	h1 := newPersistentHub(t, path, DefaultRules())
	h1.mu.Lock()
	// seat 0 is a person, the rest are bots
	h1.seats[0] = seatInfo{Taken: true, Name: "Roger", Token: "tok-roger"}
	mustOK(t, h1.fillBots())
	h1.syncNamesLocked()
	playHands(t, h1, 3)
	g1 := h1.game
	wantScores := [2]int{g1.Teams[0].Score, g1.Teams[1].Score}
	wantHands, wantDealer, wantNo := len(g1.History), g1.Dealer, g1.HandNo
	h1.mu.Unlock()
	if wantHands != 3 {
		t.Fatalf("expected 3 hands, got %d", wantHands)
	}

	// "restart": a brand new hub reading the same file
	h2 := newPersistentHub(t, path, DefaultRules())
	h2.mu.Lock()
	defer h2.mu.Unlock()
	g := h2.game
	if g.Phase != PhaseIdle || g.HandNo != wantNo || g.Dealer != wantDealer {
		t.Errorf("restored phase %s hand %d dealer %d; want idle / %d / %d", g.Phase, g.HandNo, g.Dealer, wantNo, wantDealer)
	}
	if got := [2]int{g.Teams[0].Score, g.Teams[1].Score}; got != wantScores {
		t.Errorf("scores %v, want %v", got, wantScores)
	}
	if len(g.History) != wantHands || g.History[2].Teams[0].Total != wantScores[0] {
		t.Errorf("history not restored: %d hands", len(g.History))
	}
	if s := h2.seats[0]; !s.Taken || s.Bot || s.Token != "tok-roger" || s.Name != "Roger" {
		t.Errorf("the person's seat (and token, so their phone can rejoin) must come back: %+v", s)
	}
	if !h2.seats[1].Bot || !h2.seats[3].Bot {
		t.Error("bot seats must come back")
	}
	if g.Names[0] != "Roger" {
		t.Errorf("names: %v", g.Names)
	}
	// the next deal carries on: next dealer, next hand number, scores kept
	mustOK(t, h2.startHand())
	if g.HandNo != wantNo+1 || g.Dealer != (wantDealer+1)%4 {
		t.Errorf("after restart the deal should move on: hand %d dealer %d", g.HandNo, g.Dealer)
	}
	if g.Teams[0].Score != wantScores[0] {
		t.Error("scores must carry into the next hand")
	}
}

func TestFinishedGameIsArchivedAndNextGameStartsClean(t *testing.T) {
	path := scoreFile(t)
	rules := DefaultRules()
	rules.TargetScore = 150
	h1 := newPersistentHub(t, path, rules)
	h1.mu.Lock()
	mustOK(t, h1.fillBots())
	playHands(t, h1, 50)
	if h1.game.Phase != PhaseGameOver {
		t.Fatalf("game should be over, phase %s", h1.game.Phase)
	}
	winner := h1.game.Result.GameWinner
	hands := len(h1.game.History)
	h1.mu.Unlock()

	var d diskData
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	if d.Current != nil || len(d.Games) != 1 {
		t.Fatalf("a won game belongs in the archive, not 'current': current=%v games=%d", d.Current != nil, len(d.Games))
	}
	if sg := d.Games[0]; sg.Status != statusDone || sg.Winner != winner || len(sg.Hands) != hands || sg.Ended == nil || len(sg.Names) != 4 {
		t.Errorf("archived game wrong: %+v", sg.summary())
	}

	h2 := newPersistentHub(t, path, rules)
	h2.mu.Lock()
	defer h2.mu.Unlock()
	if h2.game.HandNo != 0 || len(h2.game.History) != 0 || h2.game.Teams[0].Score != 0 {
		t.Error("after a finished game the table starts a clean game")
	}
	if len(h2.archive) != 1 {
		t.Error("the archive must survive")
	}
	if !h2.seats[0].Taken {
		t.Error("seats are kept so everyone can play again")
	}
}

func TestResetFilesTheGameAsAbandoned(t *testing.T) {
	path := scoreFile(t)
	h := newPersistentHub(t, path, DefaultRules())
	h.mu.Lock()
	mustOK(t, h.fillBots())
	playHands(t, h, 2)
	h.reset()
	h.persistLocked()
	got := h.archive
	h.mu.Unlock()
	if len(got) != 1 || got[0].Status != statusAbandon || len(got[0].Hands) != 2 {
		t.Fatalf("abandoned game not archived: %+v", got)
	}
	h2 := newPersistentHub(t, path, DefaultRules())
	if len(h2.archive) != 1 || h2.game.HandNo != 0 {
		t.Error("reset game should be in history and the new game empty after a restart")
	}
	// an empty table that is reset again adds nothing
	h2.mu.Lock()
	h2.reset()
	n := len(h2.archive)
	h2.mu.Unlock()
	if n != 1 {
		t.Errorf("resetting an empty table must not add to the history, archive has %d", n)
	}
}

// A hub in the "game just won" state, with people in the seats named by humans.
func wonGameHub(t *testing.T, dealers []int, winner int, bots ...int) *Hub {
	t.Helper()
	h := NewHub(DefaultRules(), 0)
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := 0; i < 4; i++ {
		h.seats[i] = seatInfo{Taken: true, Name: "P" + string(rune('0'+i)), Token: "t" + string(rune('0'+i))}
	}
	for _, b := range bots {
		h.seats[b].Bot = true
	}
	h.syncNamesLocked()
	g := h.game
	for i, d := range dealers {
		g.History = append(g.History, HandResult{HandNo: i + 1, Dealer: d, GameWinner: -1})
	}
	g.Result = &HandResult{HandNo: len(dealers), GameWinner: winner}
	g.History[len(g.History)-1].GameWinner = winner
	g.HandNo = len(dealers)
	g.Phase = PhaseGameOver
	return h
}

func TestOnlyTheWinningTeamsLastDealerWritesNotes(t *testing.T) {
	cases := []struct {
		name    string
		dealers []int
		winner  int
		bots    []int
		want    int
	}{
		{"last dealer on the winning team", []int{0, 1, 2, 3}, 1, nil, 3},     // dealers 1 then 3 are team 1: the latest is 3
		{"the last dealer was on the losing team", []int{0, 1, 2}, 1, nil, 1}, // team 1 last dealt as seat 1
		{"team 0 wins, dealt most recently by 2", []int{0, 1, 2, 3, 0, 1}, 0, nil, 0},
		{"that dealer is a bot, so a human teammate", []int{0, 1, 2}, 0, []int{2}, 0},
		{"winners never dealt: first human on the team", []int{0}, 1, nil, 1},
		{"winners are all bots: nobody", []int{0, 1}, 1, []int{1, 3}, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := wonGameHub(t, c.dealers, c.winner, c.bots...)
			h.mu.Lock()
			defer h.mu.Unlock()
			if got := h.scorekeeperLocked(); got != c.want {
				t.Fatalf("scorekeeper = %d, want %d", got, c.want)
			}
		})
	}
	t.Run("nobody until the game is won", func(t *testing.T) {
		h := wonGameHub(t, []int{0, 1}, 0)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.game.Phase = PhaseHandOver
		if h.scorekeeperLocked() != -1 {
			t.Error("notes are for a finished game")
		}
	})
}

func TestNotesAreAddedByTheScorekeeperAndPersisted(t *testing.T) {
	path := scoreFile(t)
	h := wonGameHub(t, []int{0, 1, 2, 3}, 1, nil...) // scorekeeper is seat 3
	h.mu.Lock()
	mustOK(t, h.EnablePersistenceLockedForTest(path))
	keeper, teammate, opponent := &Client{seat: 3}, &Client{seat: 1}, &Client{seat: 0}

	mustFail(t, h.addNoteLocked(opponent, "we were robbed"), "only the winning team's most recent dealer")
	mustFail(t, h.addNoteLocked(teammate, "my turn"), "only the winning team's most recent dealer")
	mustFail(t, h.addNoteLocked(&Client{seat: -1}, "spectator"), "only the winning team's most recent dealer")
	mustFail(t, h.addNoteLocked(keeper, "   \n "), "write something")
	mustOK(t, h.addNoteLocked(keeper, "  Great comeback!\r\nSee you at Christmas  "))
	mustOK(t, h.addNoteLocked(keeper, strings.Repeat("x", 5000)))
	if n := h.cur.Notes[0]; n.Text != "Great comeback!\nSee you at Christmas" || n.Author != "P3" || n.Seat != 3 || n.ID != 1 {
		t.Errorf("note not cleaned or attributed: %+v", n)
	}
	if l := len([]rune(h.cur.Notes[1].Text)); l != maxNoteRunes {
		t.Errorf("long notes are cut to %d characters, got %d", maxNoteRunes, l)
	}
	mustFail(t, h.deleteNoteLocked(opponent, 1), "only the winning team's most recent dealer")
	mustOK(t, h.deleteNoteLocked(keeper, 2))
	mustFail(t, h.deleteNoteLocked(keeper, 2), "already gone")
	h.persistLocked()
	id := h.cur.ID
	// the state message tells clients who may write
	var st outState
	json.Unmarshal(h.stateBytes(3), &st)
	if st.Scorekeeper != 3 || len(st.Notes) != 1 {
		t.Errorf("state: scorekeeper %d, notes %d", st.Scorekeeper, len(st.Notes))
	}
	h.mu.Unlock()

	// a restart keeps the notes with the game
	h2 := newPersistentHub(t, path, DefaultRules())
	h2.mu.Lock()
	defer h2.mu.Unlock()
	g := h2.gameLocked(id)
	if g == nil || len(g.Notes) != 1 || g.Notes[0].Text != "Great comeback!\nSee you at Christmas" {
		t.Fatalf("notes did not survive: %+v", g)
	}
}

// EnablePersistenceLockedForTest is EnablePersistence for a hub whose mutex the test already holds
// and whose game state is already set up (it must not be replaced).
func (h *Hub) EnablePersistenceLockedForTest(path string) error {
	st, err := OpenStore(path)
	if err != nil {
		return err
	}
	h.store = st
	return nil
}

func TestNotesCountLimit(t *testing.T) {
	h := wonGameHub(t, []int{0, 1}, 0)
	h.mu.Lock()
	defer h.mu.Unlock()
	keeper := &Client{seat: 0}
	for i := 0; i < maxNotesGame; i++ {
		mustOK(t, h.addNoteLocked(keeper, "note"))
	}
	mustFail(t, h.addNoteLocked(keeper, "one more"), "limit")
}

func TestNewGameAfterNotesKeepsTheOldGameAndItsNotes(t *testing.T) {
	h := wonGameHub(t, []int{0, 1}, 0)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.persistLocked() // files the won game
	mustOK(t, h.addNoteLocked(&Client{seat: 0}, "first game notes"))
	old := h.cur
	h.game = NewGame(h.rules)
	h.newRecordLocked() // what the "newgame" command does
	h.persistLocked()
	if h.cur == old || len(h.cur.Notes) != 0 {
		t.Error("the new game gets its own empty record")
	}
	if len(h.archive) != 1 || h.archive[0] != old || len(old.Notes) != 1 || old.Status != statusDone {
		t.Errorf("old game and its note must stay in the archive: %+v", h.archive)
	}
	if len(old.Names) != 4 || old.Names[0] != "P0" {
		t.Errorf("a finished game keeps the names it had: %v", old.Names)
	}
}

func TestCorruptFileIsSetAsideNotFatal(t *testing.T) {
	path := scoreFile(t)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("{ this is not json"), 0o600)
	h := NewHub(DefaultRules(), 0)
	if err := h.EnablePersistence(path, false); err != nil {
		t.Fatalf("a damaged file must not stop the server: %v", err)
	}
	matches, _ := filepath.Glob(path + ".unreadable-*")
	if len(matches) != 1 {
		t.Errorf("the damaged file should be kept for inspection: %v", matches)
	}
	if h.game.HandNo != 0 {
		t.Error("starts fresh")
	}
}

func TestSaveIsAtomicPrivateAndSkipsNoChange(t *testing.T) {
	path := scoreFile(t)
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &diskData{Players: 4}
	mustOK(t, st.Save(d))
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("the file holds seat tokens, mode is %v", fi.Mode().Perm())
	}
	mod := fi.ModTime()
	time.Sleep(20 * time.Millisecond)
	mustOK(t, st.Save(d))
	if fi2, _ := os.Stat(path); !fi2.ModTime().Equal(mod) {
		t.Error("an unchanged state should not be rewritten")
	}
	d.Players = 6
	mustOK(t, st.Save(d))
	files, _ := os.ReadDir(filepath.Dir(path))
	if len(files) != 1 {
		t.Errorf("no temp files should be left behind: %v", files)
	}
}

func TestHistoryEndpoints(t *testing.T) {
	path := scoreFile(t)
	rules := DefaultRules()
	rules.TargetScore = 150
	h := newPersistentHub(t, path, rules)
	h.mu.Lock()
	mustOK(t, h.fillBots())
	playHands(t, h, 50) // game 1: finished
	finished := h.cur.ID
	h.rules.TargetScore = 1000000 // so that game 2 is still being played after one hand
	h.game = NewGame(h.rules)
	h.newRecordLocked()
	h.syncNamesLocked()
	playHands(t, h, 1) // game 2: one hand in
	playing := h.cur.ID
	h.mu.Unlock()

	srv := httptest.NewServer(h.routes("0"))
	defer srv.Close()
	var list struct {
		Games []GameSummary `json:"games"`
	}
	getJSON(t, srv.URL+"/api/games", &list)
	if len(list.Games) != 2 || list.Games[0].ID != playing || list.Games[0].Status != statusPlaying || list.Games[1].ID != finished || list.Games[1].Status != statusDone {
		t.Fatalf("list should have the game in progress first, then the finished one: %+v", list.Games)
	}
	if list.Games[1].Winner < 0 || list.Games[1].Scores[list.Games[1].Winner] < 150 || list.Games[1].Hands < 1 {
		t.Errorf("summary of the finished game: %+v", list.Games[1])
	}
	var full SavedGame
	getJSON(t, srv.URL+"/api/games/"+finished, &full)
	if len(full.Hands) != list.Games[1].Hands || full.Notes == nil {
		t.Errorf("full game: %d hands", len(full.Hands))
	}
	if resp, _ := http.Get(srv.URL + "/api/games/nope"); resp.StatusCode != 404 {
		t.Errorf("unknown game should be a 404, got %d", resp.StatusCode)
	}
	if resp, _ := http.Post(srv.URL+"/api/games", "application/json", strings.NewReader("{}")); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("history is read-only, got %d", resp.StatusCode)
	}
	if resp, _ := http.Get(srv.URL + "/history"); resp.StatusCode != 200 {
		t.Errorf("/history page: %d", resp.StatusCode)
	}
	// with a game in progress the player count can not be changed from the opening screen
	var pi map[string]any
	getJSON(t, srv.URL+"/api/players", &pi)
	if pi["locked"] != true {
		t.Errorf("player count should be locked once a hand has been played: %v", pi)
	}
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestRestoredGameLocksPlayerCountAndKeepsItsSize(t *testing.T) {
	path := scoreFile(t)
	rules := DefaultRules()
	rules.Players = 6
	h := newPersistentHub(t, path, rules)
	h.mu.Lock()
	mustOK(t, h.fillBots())
	playHands(t, h, 2)
	h.mu.Unlock()

	// restart with the default flag (4) - the saved six-player game wins
	h2 := newPersistentHub(t, path, DefaultRules())
	h2.mu.Lock()
	defer h2.mu.Unlock()
	if h2.game.PlayerCount() != 6 || len(h2.game.History) != 2 {
		t.Fatalf("saved six-player game should be restored as such: %d players, %d hands", h2.game.PlayerCount(), len(h2.game.History))
	}
	mustFail(t, h2.setPlayersLocked(4), "before the first hand")
	mustOK(t, h2.startHand())
}
