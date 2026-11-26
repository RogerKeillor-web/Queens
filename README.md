# Queens

A four-player partnership card game. Go server, JavaScript browser clients, talking over WebSockets.

    go run .                 # then open http://localhost:8080
    go run . -addr :9000 -bot-delay 800ms -target 2000 -players 6
    go test -race ./...

- `/table`  spectator view (TV / laptop): both teams' melds, stock, discard, scores, whose turn, next dealer, which team counts first.
- `/play`   player view (phone / tablet / desktop): your hand, stock, discard, team melds, auto-sort toggle, drag-to-reorder (touch or mouse).
- The table screen has a lobby: choose 4 or 6 players, seat players, "Fill empty seats with bots", "Deal first hand". Bots let one person try the game alone.

The WebSocket layer (`ws.go`) is a small dependency-free RFC 6455 implementation, so the server builds with the standard library only and the web files are embedded in the binary.

## Rule decisions (where the notes were open)

| Topic | Decision | Change with |
|---|---|---|
| Wild cards | Only 2s. Jokers are not wild (they are their own rank: 3 jokers make a meld) | `-jokers-wild` makes jokers wild once the team is down |
| Meld | 3+ cards of one rank, naturals must outnumber wilds; one meld per rank per team | |
| Taking the pile | Team must already be down; need 2 naturals of the top rank, or 1 natural + 1 wild; a wild on top or a rank the team already melded blocks it | `-pickup-requires-down=false` |
| First player of a hand | Must draw from the stock | |
| Going out | Empty your hand (by melding or discarding) | |
| Scoring | Winners add melds; losers add melds and subtract hand; non-dealing team counts first | |
| Target | Scores accumulate over as many hands as it takes; first team to 2000 wins the game | `-target` |
| Instant 100-point deal bonus | Not implemented (flag reserved). The notes are ambiguous about what hand triggers it | |
| Players | 4 (teams of 2) or 6 (teams of 3). Seats run clockwise and teammates alternate with opponents all the way round (4: N, E, S, W; 6: NW, NE, E, SE, SW, W). 13 cards each, so 6 players leave a 29-card stock. A team's hand deduction counts every teammate's cards | `-players 4\|6`, or the Players buttons on the table screen before the first hand |

Hand reordering is private to each player and is not broadcast.

## Saved scores, notes and history

Queens keeps its state in a single file, `<data>/queens.json` (flag `-data`, default `data`; pass `-data ""` to turn saving off). It is written after every change (atomically, mode 0600 because it holds seat tokens) and read on start-up.

* **Restarts:** the running game's score, hand number, dealer rotation and score sheet come back, and phones rejoin their seats automatically. A hand in progress when the server stops is not saved: the table comes back idle and **Resume: deal hand N** deals the next hand. The saved game decides 4 or 6 players; `-players` only applies when set explicitly and no game is in progress. The player count is locked once the first hand is dealt; "Reset table" files the game as *not finished* and starts over.
* **Notes:** when a game is won, the winning team's most recent human dealer (the *scorekeeper*) sees a box on their phone to add or delete notes (up to 1000 characters each, 100 per game). Everyone else sees them read-only. Notes are saved with the game and can be added until "New game" is pressed.
* **History:** `/history` (linked from the opening screen and the end-of-hand dialogs) lists every game, newest first, with the hand-drawn score sheet and notes. JSON: `GET /api/games` and `GET /api/games/{id}`.

Add `data/` to `.gitignore`.
