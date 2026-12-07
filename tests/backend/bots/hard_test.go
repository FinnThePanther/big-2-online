package bots_test

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
	"big2online/backend/internal/selfplay"
)

// withUnseen completes a hand-written view for the counting bot. unseen lists
// the cards the opponents hold, and opponents gives their hand sizes in
// ascending seat order. Played is every other card, so the hand, Played and the
// unseen cards partition the 52-card deck by construction; checkPartition
// proves it for each fixture.
func withUnseen(view game.PlayerView, unseen string, opponents [3]int) game.PlayerView {
	return withUnseenCards(view, mustCards(unseen), opponents)
}

func withUnseenCards(view game.PlayerView, unseen []cards.Card, opponents [3]int) game.PlayerView {
	hidden := map[cards.Card]bool{}
	for _, c := range unseen {
		hidden[c] = true
	}
	view.Played = nil
	for _, c := range cards.NewDeck() {
		if !hidden[c] && !slices.Contains(view.Hand, c) {
			view.Played = append(view.Played, c)
		}
	}
	next := 0
	for seat := range view.HandCounts {
		if seat != view.Seat {
			view.HandCounts[seat] = opponents[next]
			next++
		}
	}
	return view
}

// withTopUnseen gives the opponents the highest cards that are neither in the
// hand nor in the current play, as many as their hand sizes add up to. Every
// card and combination of a mid-ranked hand can then be beaten, so no
// combination is a boss and no counting rule fires: the fixture tests the plan.
func withTopUnseen(view game.PlayerView, opponents [3]int) game.PlayerView {
	want := opponents[0] + opponents[1] + opponents[2]
	deck := cards.NewDeck()
	var unseen []cards.Card
	for i := len(deck) - 1; i >= 0 && len(unseen) < want; i-- {
		if c := deck[i]; !slices.Contains(view.Hand, c) && !slices.Contains(view.CurrentPlay.Cards, c) {
			unseen = append(unseen, c)
		}
	}
	return withUnseenCards(view, unseen, opponents)
}

func checkPartition(t *testing.T, view game.PlayerView) {
	t.Helper()
	seen := map[cards.Card]bool{}
	for _, c := range slices.Concat(view.Hand, view.Played) {
		if seen[c] {
			t.Fatalf("fixture error: %s is in the hand and Played, or twice", cardString(c))
		}
		seen[c] = true
	}
	total := 0
	for _, n := range view.HandCounts {
		total += n
	}
	if len(view.Hand) != view.HandCounts[view.Seat] || total != 52-len(view.Played) {
		t.Fatalf("fixture error: %d in hand, %d played, hand counts %v: the unseen cards and the opponents' counts disagree", len(view.Hand), len(view.Played), view.HandCounts)
	}
	for _, c := range view.CurrentPlay.Cards {
		if !slices.Contains(view.Played, c) {
			t.Fatalf("fixture error: the trick card %s is not in Played", cardString(c))
		}
	}
}

type hardCase struct {
	name string
	view game.PlayerView
	want game.Action
	// alt is a legal action that a bot without the rule under test would choose.
	alt game.Action
}

// runHardCases checks each fixture's exact action with a nil and two seeded
// generators, so it also proves that Hard ignores its rng (AC6).
func runHardCases(t *testing.T, cases []hardCase) {
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkPartition(t, tc.view)
			if !isLegal(tc.view, tc.want) || !isLegal(tc.view, tc.alt) || sameAction(tc.want, tc.alt) {
				t.Fatalf("fixture error: want %s and alt %s must both be legal and different", describe(tc.want), describe(tc.alt))
			}
			for _, run := range []struct {
				name string
				rng  *rand.Rand
			}{{"nil rng", nil}, {"seed 1", newRNG(1)}, {"seed 2", newRNG(2)}, {"repeat, nil rng", nil}} {
				got, err := bots.Hard{}.Choose(tc.view, run.rng)
				if err != nil {
					t.Fatalf("%s: %v", run.name, err)
				}
				if !sameAction(got, tc.want) {
					t.Errorf("%s: got %s, want %s (not %s)", run.name, describe(got), describe(tc.want), describe(tc.alt))
				}
			}
		})
	}
}

// AC3, AC4, AC5, AC7. Every hand has a unique best plan (fewest combinations,
// then fewest singles), written beside it, so the expected action never depends
// on how ties between equally good plans are broken. Unseen cards are the
// opponents' cards; every other card not in the hand is in Played. Rows that
// test the plan, not the counting, give the opponents the highest cards, so
// nothing is a boss.
func TestHardCountsCardsToChoose(t *testing.T) {
	// lead builds a seat 0 lead and respond a seat 0 response to a played single.
	// Neither is the opening play.
	lead := func(hand, unseen string, opponents [3]int) game.PlayerView {
		return withUnseen(newView(0, hand, false), unseen, opponents)
	}
	respond := func(hand, trick, unseen string, opponents [3]int, triplets bool) game.PlayerView {
		return withUnseen(responding(newView(0, hand, triplets), combinations.Single, trick), unseen, opponents)
	}

	// Plan: single 4D, pair AC AH (2 combinations). 4D is never a boss. The pair
	// is a boss only when no unseen pair beats it: not a pair of 2s, and not AD
	// AS, which ties on rank and wins on the higher suit. Hard then leads the
	// pair; without the win line it would lead 4D, the combination with the lowest
	// card.
	const aces = "5D 6C 7H 8S 9D TC JH QS KD 5C 6H 7S 8D"
	acesHand := "4D AC AH"
	leadPair, leadSingle := playOf(0, "AC AH"), playOf(0, "4D")

	// Plan: single 4D, straight 8C-QC (2 combinations). A straight is a boss only
	// when no unseen five-card combination beats it. Each unseen set below has
	// 11 cards with no other five-card threat, held by opponents with 5, 3 and 3
	// cards, so the opponent with 5 cards could play it. Every set holds a
	// straight of 7-high or J-high that loses, so a bot that treated any unseen
	// five-card hand as a threat would fail the first case.
	straightHand := "4D 8C 9D TH JS QC"
	straightLead, straightSingle := playOf(0, "8C 9D TH JS QC"), playOf(0, "4D")
	fiveCases := []struct {
		name, unseen string
		boss         bool
	}{
		// Q-high straight 8D-QD loses to 8C-QC on the lower top suit.
		{"every unseen five-card hand loses", "8D 9C TD JH QD 3C 4C 5H 7D AH 9H", true},
		// QD and QS are both unseen: the straight must be built with QS on top.
		{"a straight with the same high rank and a higher suit beats it", "8D 9C TD JH QD QS 3C 4C 5H 7D AH", false},
		// 3H 5H 7H 9H KH.
		{"a flush beats it", "3H 5H 7H 9H KH 4C 6S 7D 9S JD JC", false},
		// 7H 7S 7D with JD JC.
		{"a full house beats it", "7H 7S 7D JD JC 3C 4C 5H 6S KD AH", false},
		// 7D 7C 7H 7S with any kicker.
		{"four of a kind beats it", "7D 7C 7H 7S 3C 4C 5H 6S 9H JD KD", false},
		// JD QS KD AH 2C is the highest-ranked straight, above Q-high.
		{"the straight J-Q-K-A-2 beats it", "JD QS KD AH 2C 3C 4C 5H 6S 7D 9S", false},
	}
	var fiveCardCases []hardCase
	for _, fc := range fiveCases {
		want, alt := straightSingle, straightLead
		if fc.boss {
			want, alt = straightLead, straightSingle
		}
		fiveCardCases = append(fiveCardCases, hardCase{"five-card boss: " + fc.name,
			lead(straightHand, fc.unseen, [3]int{5, 3, 3}), want, alt})
	}

	// Plan: single 4D, flush 6H 9H JH KH AH. A flush is compared by its cards from
	// the highest down, so the unseen hearts matter by their best five: with 2H
	// the flush 2H 8H 7H 5H 4H beats it, with QH instead the best five lose.
	// Opponents hold 5, 3 and 3 cards, and no unseen set holds another threat.
	flushHand := "4D 6H 9H JH KH AH"
	flushLead, flushSingle := playOf(0, "6H 9H JH KH AH"), playOf(0, "4D")

	// Plan: single 4D, full house 9D 9C 9H KC KS. Only a straight flush beats a
	// full house here, and the six unseen hearts are built so that their best
	// five (a plain flush) lose: with 3H the straight flush 3H 4H 5H 6H 7H, in the
	// lowest window, beats it; with AH instead nothing does. 5S sits on the same
	// rank as 5H, so the plain straight 3-4-5-6-7 the unseen cards make is not a
	// straight flush and loses; only a per-suit straight flush search finds it.
	fullHouseHand := "4D 9D 9C 9H KC KS"
	fullHouseLead, fullHouseSingle := playOf(0, "9D 9C 9H KC KS"), playOf(0, "4D")

	// Trick KC, which only the 2 or the Ace of a hand beats. The 3-combination
	// plans hold pair 9D 9C, which TD TC beats, and single 5D, which loses to
	// anything, so more than one combination is never a boss.
	const holdUnseen = "TD TC JD JC 3C 3H 4C 4H 6D 6H 8D"
	const twosPlayed = holdUnseen + " 8H"    // no 2 is unseen
	const lastTwoUnseen = holdUnseen + " 2S" // 2S is still unseen, so 2D can be beaten

	// topLead and topRespond build plan-only rows: seat 0 leads, or answers a
	// played single, against opponents holding the highest cards.
	topLead := func(seat int, hand string, opponents [3]int, triplets bool) game.PlayerView {
		return withTopUnseen(newView(seat, hand, triplets), opponents)
	}
	topRespond := func(hand, trick string, opponents [3]int) game.PlayerView {
		return withTopUnseen(responding(newView(0, hand, false), combinations.Single, trick), opponents)
	}
	// Plan: straight 3D-7D, pairs 9C 9H, JD JS and KC KH, singles QS and AD
	// (7 combinations). No other straight, flush or full house exists in the hand.
	const openingHand = "3D 4C 5H 6S 7D 9C 9H JD JS KC KH QS AD"

	cases := []hardCase{
		// Lead rule 2: with at most one non-boss, lead the lowest boss.
		{"lead: a pair with nothing unseen to beat it is led", lead(acesHand, aces+" 2S AD 9H", [3]int{6, 5, 5}), leadPair, leadSingle},
		{"lead: an unseen pair of 2s keeps the pair from being a boss", lead(acesHand, aces+" 2S 2D AD", [3]int{6, 5, 5}), leadSingle, leadPair},
		{"lead: an unseen AD AS keeps the pair from being a boss", lead(acesHand, aces+" 2S AD AS", [3]int{6, 5, 5}), leadSingle, leadPair},

		// Plan: pair 4D 4C, single 2S. 2S is a boss. An opponent has at most two
		// cards on every row, which is danger, so a lead that is not the win line
		// is the lowest multi-card combination, the pair.
		{"lead: a pair larger than every opponent's hand is a boss", lead("4D 4C 2S", "5D 5C 6H", [3]int{1, 1, 1}), playOf(0, "4D 4C"), playOf(0, "2S")},
		{"lead: an opponent with two cards could hold the pair that beats it", lead("4D 4C 2S", "5D 5C 6H 7S", [3]int{1, 1, 2}), playOf(0, "2S"), playOf(0, "4D 4C")},

		{"five-card boss: the best five of six unseen hearts beat a flush", lead(flushHand, "2H 3H 4H 5H 7H 8H 3C 5C 9C JC TD", [3]int{5, 3, 3}), flushSingle, flushLead},
		{"five-card boss: the best five of six unseen hearts lose to the flush", lead(flushHand, "QH 3H 4H 5H 7H 8H 3C 5C 9C JC TD", [3]int{5, 3, 3}), flushLead, flushSingle},

		{"five-card boss: a straight flush 3-4-5-6-7 is the only threat to a full house", lead(fullHouseHand, "3H 4H 5H 6H 7H QH 6C 7D 5S JC QD", [3]int{5, 3, 3}), fullHouseSingle, fullHouseLead},
		{"five-card boss: the same hearts without the straight flush lose to the full house", lead(fullHouseHand, "AH 4H 5H 6H 7H QH 6C 7D 5S JC QD", [3]int{5, 3, 3}), fullHouseLead, fullHouseSingle},

		// Respond rule 2. Plan: three singles 8D, AS, 2S. With every 2 played, AS and
		// 2S are bosses and 8D is not. Hard takes the trick with the boss that holds
		// the lowest card, AS, rather than its weakest card 8D. With 2H unseen AS is
		// no boss, two combinations are not bosses, and Hard plays the weakest.
		{"respond: with one non-boss left, take the trick with the lowest boss", respond("8D AS 2S", "6C", "4D 4C 4H 5D 5C 5H 9D 9C 9H JD JC JH", [3]int{4, 4, 4}, false), playOf(0, "AS"), playOf(0, "8D")},
		{"respond: an unseen 2 leaves two non-bosses, so the weakest card is played", respond("8D AS 2S", "6C", "4D 4C 4H 5D 5C 5H 9D 9C 9H JD JC 2H", [3]int{4, 4, 4}, false), playOf(0, "8D"), playOf(0, "AS")},

		// Respond rule 3. Plan: three singles 6D, 9C, KH, all non-bosses, so rule 2
		// does not apply. An opponent with exactly one card is blocked by the
		// highest card; with two cards, or against a pair, nothing changes.
		{"respond: an opponent with one card gets the highest single", respond("6D 9C KH", "5C", "3D 4D 4C 7D 8H TD JS QC AD AC 2D", [3]int{1, 5, 5}, false), playOf(0, "KH"), playOf(0, "6D")},
		{"respond: an opponent with two cards is not blocked", respond("6D 9C KH", "5C", "3D 4D 4C 7D 8H TD JS QC AD AC 2D", [3]int{2, 4, 5}, false), playOf(0, "6D"), playOf(0, "KH")},
		// Plan: pairs 5D 5C and 9H 9S, single KD. The highest-card block is for singles only.
		{"respond: an opponent with one card does not change the answer to a pair",
			withUnseen(responding(newView(0, "5D 5C 9H 9S KD", false), combinations.Pair, "4D 4C"), "6D 6C 7D 7C 8D 8C TD TC JD JC QD QC AC", [3]int{1, 6, 6}),
			playOf(0, "5D 5C"), playOf(0, "9H 9S")},

		// Respond rule 4, the hold-2s rule: with more than two combinations and no
		// opponent on two cards or fewer, pass rather than play any 2, boss or not.
		// Plan: single 5D, pair 9D 9C, single 2D. TD TC beat the pair, so more than
		// one combination is never a boss. With 2S unseen the 2D is no boss and is
		// still held.
		{"respond: a 2 is held although 2S can still beat it", respond("5D 9D 9C 2D", "KC", lastTwoUnseen, [3]int{4, 4, 4}, false), passOf(0), playOf(0, "2D")},
		// A boss 2 held on the breaking path. Plan: single 5D, pair 9D 9C, pair 2D
		// 2S. Nothing intact beats KC, so the candidate is the 2D that breaks the
		// pair. Pair 2D 2S is a boss, and 2D alone is held anyway.
		{"respond: a 2 that breaks a pair is held", respond("5D 9D 9C 2D 2S", "KC", twosPlayed, [3]int{4, 4, 4}, false), passOf(0), playOf(0, "2D")},
		// The same hand as the first row of this group, with the danger exception.
		{"respond: a 2 is played when an opponent has two cards", respond("5D 9D 9C 2D", "KC", twosPlayed, [3]int{2, 5, 5}, false), playOf(0, "2D"), passOf(0)},
		{"respond: three cards is not danger, so the 2 is held", respond("5D 9D 9C 2D", "KC", twosPlayed, [3]int{3, 4, 5}, false), passOf(0), playOf(0, "2D")},
		// Plan: pair 9D 9C, single 2D, two combinations. With 2S unseen neither is a
		// boss, so only the plan size can make Hard play the 2.
		{"respond: a 2 is played when the plan has two combinations", respond("9D 9C 2D", "KC", lastTwoUnseen, [3]int{4, 4, 4}, false), playOf(0, "2D"), passOf(0)},
		// Plan: single 5D, pair 9D 9C, single AS. With every 2 played AS is a boss, but it is no 2.
		{"respond: a boss that is not a 2 is played", respond("5D 9D 9C AS", "KC", twosPlayed, [3]int{4, 4, 4}, false), playOf(0, "AS"), passOf(0)},

		// AC7, triplets. Hand 5D 5C 5H 2S. With triplets on the plan is triplet plus
		// 2S (2 combinations), so 2S is the only boss that beats KC and is played.
		// With triplets off it is pair plus two singles (3 combinations, 2 non-bosses),
		// so the 2S is held.
		{"triplets on: the triplet is a plan combination", respond("5D 5C 5H 2S", "KC", twosPlayed, [3]int{4, 4, 4}, true), playOf(0, "2S"), passOf(0)},
		{"triplets off: the plan has no standalone triplet", respond("5D 5C 5H 2S", "KC", twosPlayed, [3]int{4, 4, 4}, false), passOf(0), playOf(0, "2S")},

		// The plan itself: lead and response without any counting rule firing.
		// Opening: the lead is the combination holding 3D, not 3D alone.
		{"plan: the opening leads the multi-card combination holding 3D", asOpening(newView(2, openingHand, false)), playOf(2, "3D 4C 5H 6S 7D"), playOf(2, "3D")},
		// Plan: pair 4D 4C, singles 8H 9S KD (4 combinations).
		{"plan: a lead plays the pair holding the lowest card", topLead(3, "4D 4C 8H 9S KD", [3]int{4, 4, 4}, false), playOf(3, "4D 4C"), playOf(3, "4D")},
		// Plan: pairs 7C 7H and 9D 9S, singles 4D and JC (4 combinations, 2 singles).
		{"plan: a lead plays the single holding the lowest card", topLead(1, "4D 7C 7H 9D 9S JC", [3]int{4, 4, 4}, false), playOf(1, "4D"), playOf(1, "7C 7H")},
		// Plan with triplets on: triplets 5D 5C 5H and 9D 9C 9H (2 combinations, 0
		// singles). A full house plus a single also has 2 combinations but a single.
		{"plan: two triplets beat a full house plus a single", topLead(0, "5D 5C 5H 9D 9C 9H", [3]int{4, 4, 4}, true), playOf(0, "5D 5C 5H"), playOf(0, "5D")},
		// Plan: singles 9D and JC. The seat's own two cards are not danger.
		{"plan: the seat's own small hand is not danger", topLead(0, "9D JC", [3]int{4, 4, 4}, false), playOf(0, "9D"), playOf(0, "JC")},
		// Danger mode: an opponent on two cards or fewer.
		{"danger: a lead plays the lowest multi-card combination", topLead(1, "4D 7C 7H 9D 9S JC", [3]int{2, 5, 5}, false), playOf(1, "7C 7H"), playOf(1, "4D")},
		{"danger: a lead plays the highest single when the plan has only singles", topLead(0, "4D 7C 9H JS KD", [3]int{1, 5, 6}, false), playOf(0, "KD"), playOf(0, "4D")},
		// Plan: pair 7D 7C, singles 9H KS. Against 6C, 7D is the weakest beating
		// card but breaks the pair, so the intact 9H is played.
		{"plan: a response keeps the pair intact", topRespond("7D 7C 9H KS", "6C", [3]int{4, 4, 4}), playOf(0, "9H"), playOf(0, "7D")},
		// The same hand with an opponent on two cards: danger changes the lead and the
		// 2-holding, not the response, so the pair is still kept intact.
		{"danger: a response still keeps the pair intact", topRespond("7D 7C 9H KS", "6C", [3]int{2, 5, 5}), playOf(0, "9H"), playOf(0, "7D")},
		// Plan: pairs 7D 7C and JH JS. Against 8S nothing intact beats the trick, so
		// the weakest beating card JH breaks a pair.
		{"plan: a response breaks a pair only when nothing intact beats the trick", topRespond("7D 7C JH JS", "8S", [3]int{4, 4, 4}), playOf(0, "JH"), passOf(0)},
	}
	runHardCases(t, slices.Concat(cases, fiveCardCases))
}

// Pass is the only legal move for a seat that already passed and for a hand
// that cannot beat the trick, and Hard passes without planning.
func TestHardPassesWhenPassIsTheOnlyMove(t *testing.T) {
	for name, view := range map[string]game.PlayerView{
		"a seat that already passed": withTopUnseen(alreadyPassed(responding(newView(2, "9S 2S", false), combinations.Single, "7C")), [3]int{4, 4, 4}),
		"nothing beats the trick":    withTopUnseen(responding(newView(0, "3D 5C", false), combinations.Single, "2S"), [3]int{4, 4, 4}),
	} {
		t.Run(name, func(t *testing.T) {
			checkPartition(t, view)
			got, err := bots.Hard{}.Choose(view, nil)
			if err != nil || !sameAction(got, passOf(view.Seat)) {
				t.Errorf("got %s (err %v), want pass", describe(got), err)
			}
		})
	}
}

// A view without a legal move is an error.
func TestHardErrorsWithoutALegalMove(t *testing.T) {
	notTurn := newView(0, "3D 4C", false)
	notTurn.Turn = 1
	if action, err := (bots.Hard{}).Choose(notTurn, nil); err == nil {
		t.Errorf("Choose out of turn = %s, want error", describe(action))
	}
}

// AC2: the Hard seat's view, and so its choice, does not depend on the
// opponents' unplayed cards. Take a seeded game and the position after k of its
// actions. Swap the highest unplayed card of two opponents of the seat on turn
// in the deal, replay the same actions, and compare. The deals differ, as the
// opponents' hands show, but the Hard seat's view must not.
func TestHardSeesNothingOfUnplayedOpponentCards(t *testing.T) {
	easy := [4]bots.Bot{bots.Easy{}, bots.Easy{}, bots.Easy{}, bots.Easy{}}
	threeOfDiamonds := cards.Card{Rank: cards.Three, Suit: cards.Diamonds}
	for _, tc := range []struct {
		seed     uint64
		triplets bool
	}{{11, false}, {12, true}, {13, false}} {
		rules := combinations.Rules{AllowTriplets: tc.triplets}
		result, err := selfplay.Run(tc.seed, 1, rules, easy)
		if err != nil {
			t.Fatal(err)
		}
		actions := result.Games[0].Actions
		deck, err := cards.Shuffle(cards.NewDeck(), rand.New(rand.NewPCG(tc.seed, 0)))
		if err != nil {
			t.Fatal(err)
		}
		replay := func(deck []cards.Card, k int) game.State {
			state, err := game.New(deck, rules)
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range actions[:k] {
				if state, err = state.Apply(action); err != nil {
					t.Fatalf("seed %d: replaying %+v: %v", tc.seed, action, err)
				}
			}
			return state
		}

		for step := range 5 {
			k := len(actions) * step / 5
			original := replay(deck, k)
			snapshot, err := original.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			hardSeat := snapshot.Turn

			// The highest unplayed card of two opponents that still hold cards,
			// never the 3D that starts the game.
			var opponents, swapped []int
			for seat := range 4 {
				if seat == hardSeat {
					continue
				}
				hand := slices.DeleteFunc(slices.Clone(snapshot.Hands[seat]), func(c cards.Card) bool { return c == threeOfDiamonds })
				if len(hand) == 0 {
					continue
				}
				opponents = append(opponents, seat)
				swapped = append(swapped, slices.Index(deck, slices.MaxFunc(hand, cards.Compare)))
				if len(opponents) == 2 {
					break
				}
			}
			if len(opponents) < 2 {
				continue
			}
			altered := slices.Clone(deck)
			altered[swapped[0]], altered[swapped[1]] = altered[swapped[1]], altered[swapped[0]]
			changed := replay(altered, k)

			after, err := changed.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			if reflect.DeepEqual(after.Hands[opponents[0]], snapshot.Hands[opponents[0]]) {
				t.Fatalf("seed %d, k=%d: the swap did not change the opponents' hands", tc.seed, k)
			}

			viewBefore, err := original.ViewFor(hardSeat)
			if err != nil {
				t.Fatal(err)
			}
			viewAfter, err := changed.ViewFor(hardSeat)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(viewBefore, viewAfter) {
				t.Fatalf("seed %d, k=%d: the Hard seat's view depends on the opponents' unplayed cards:\n%+v\n%+v", tc.seed, k, viewBefore, viewAfter)
			}
			chosenBefore, err1 := bots.Hard{}.Choose(viewBefore, nil)
			chosenAfter, err2 := bots.Hard{}.Choose(viewAfter, nil)
			if err1 != nil || err2 != nil || !sameAction(chosenBefore, chosenAfter) {
				t.Fatalf("seed %d, k=%d: Hard chose %s (%v) and %s (%v)", tc.seed, k, describe(chosenBefore), err1, describe(chosenAfter), err2)
			}
		}
	}
}

func TestHardIgnoresFinishedOpponentsForDanger(t *testing.T) {
	// Seat 1 already finished (0 cards), while seats 2 and 3 still hold 6 cards.
	// Hard holds 4 singles including a 2; with no active opponent in danger it
	// must hold back the 2 (pass) instead of treating count=0 as danger.
	view := game.PlayerView{
		Seat: 0,
		Hand: []cards.Card{
			{Rank: cards.Four, Suit: cards.Diamonds},
			{Rank: cards.Six, Suit: cards.Clubs},
			{Rank: cards.Eight, Suit: cards.Hearts},
			{Rank: cards.Two, Suit: cards.Diamonds},
		},
		HandCounts:  [4]int{4, 0, 6, 6},
		Turn:        0,
		CurrentPlay: combinations.Combination{Type: combinations.Single, Cards: []cards.Card{{Rank: cards.Ace, Suit: cards.Spades}}},
		LastPlayer:  3,
		Winner:      -1,
		Placements:  []int{1},
	}
	got, err := bots.Hard{}.Choose(view, nil)
	if err != nil {
		t.Fatalf("Hard.Choose: %v", err)
	}
	if got.Kind != game.Pass {
		t.Fatalf("Hard chose %s with finished opponent at 0 cards; want pass (not danger)", describe(got))
	}
}
