// Names for the UI: matches, rounds, groups and time slots ("Halbfinale
// · Spiel 2", "Gruppe B", "Gewinnerbaum Runde 2 · Verliererbaum Runde 1").
// Deliberately here and not in competition: these names are for display,
// prompts and the log; the tournament logic does not need them. The basis is
// only the structure of the plans (stage, round, position, time slot rules).
// Go decides which kind of name applies and passes it as LabelParts; the
// words come from the messages tournaments.round_label and
// tournaments.match_label. The log stores LabelParts (JSON) and shows them later.

package tournaments

import (
	"fmt"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
)

// Kinds of a round or match name (LabelParts.Kind); the message
// tournaments.round_label maps them to words.
const (
	labelKindFinal             = "final"
	labelKindSemiFinal         = "semi_final"
	labelKindQuarterFinal      = "quarter_final"
	labelKindRound             = "round"
	labelKindWinnersRound      = "winners_round"
	labelKindWinnersFinal      = "winners_final"
	labelKindLosersRound       = "losers_round"
	labelKindLosersFinal       = "losers_final"
	labelKindGrandFinal        = "grand_final"
	labelKindGrandFinalRematch = "grand_final_rematch"
	labelKindSwissRound        = "swiss_round"
	labelKindThirdPlace        = "third_place"
	labelKindGroupRound        = "group_round"
	labelKindGroupMatch        = "group_match"
)

// LabelParts describes the name of a round or a match as data: Kind says
// which wording applies, Round, Position (1-based, 0 = no match number) and Group
// (letter) fill in the numbers. The log stores it in its details.
type LabelParts struct {
	Kind     string `json:"kind"`
	Round    int    `json:"round,omitempty"`
	Position int    `json:"position,omitempty"`
	Group    string `json:"group,omitempty"`
}

// String returns the name as text.
func (parts LabelParts) String() string {
	return messages.TextWith("tournaments.match_label", parts)
}

// timeSlotName is the name of a time slot: one round name or, when several
// stages play in the time slot, their names one after another.
type timeSlotName []LabelParts

// String returns the name of the time slot as text.
func (name timeSlotName) String() string {
	return messages.TextWith("tournaments.time_slot_label", []LabelParts(name))
}

// matchLabelOf names a match of the engine for prompts and the log:
// matchLabel with the round count of its stage or its group.
func matchLabelOf(state *competition.State, match *competition.Match) string {
	return matchLabelPartsOf(state, match).String()
}

// matchLabelPartsOf is matchLabelOf as data (for the log).
func matchLabelPartsOf(state *competition.State, match *competition.Match) LabelParts {
	return matchLabelParts(match.Stage, match.GroupNumber, match.Round, match.Position, state.RoundCountOf(match))
}

// Label names the team and the place it would give up: "Name (Gruppe A)" or "Name (Schweizer Runde 3 · Spiel 2)".
func (team SwappableTeam) Label() string {
	if team.GroupNumber > 0 {
		return messages.TextWith("tournaments.swappable_team_in_group", map[string]any{"Team": team.TeamLabel, "Group": GroupLetter(team.GroupNumber)})
	}
	return messages.TextWith("tournaments.swappable_team_in_match", map[string]any{"Team": team.TeamLabel, "Match": team.Match.String()})
}

// matchLabel names a match for messages and the log; see matchLabelParts.
func matchLabel(stage string, groupNumber, round, position, roundCount int) string {
	return matchLabelParts(stage, groupNumber, round, position, roundCount).String()
}

// matchLabelParts names a match. In the knockout brackets
// "Halbfinale · Spiel 2" resp. "Gewinnerbaum Runde 2 · Spiel 1", in the last
// round of a stage (only one match) only the round name ("Finale", "Finale
// Verliererbaum", "Großes Finale – Rückspiel"); roundCount is the number of
// rounds of the stage. position is 0-based. Group and Swiss matches
// are called "Gruppe A · Runde 2 · Spiel 1" resp. "Schweizer Runde 2 · Spiel 1".
func matchLabelParts(stage string, groupNumber, round, position, roundCount int) LabelParts {
	switch stage {
	case competition.StageBracket, competition.StagePlayoff, competition.StageWinners, competition.StageLosers:
		parts := stageRoundParts(stage, round, roundCount)
		if round != roundCount {
			parts.Position = position + 1
		}
		return parts
	case competition.StageGrandFinal, competition.StageThirdPlace:
		return stageRoundParts(stage, round, roundCount)
	case competition.StageGroup:
		return LabelParts{Kind: labelKindGroupMatch, Group: GroupLetter(groupNumber), Round: round, Position: position + 1}
	case competition.StageSwiss:
		parts := stageRoundParts(stage, round, roundCount)
		parts.Position = position + 1
		return parts
	}
	return LabelParts{Kind: labelKindRound, Round: round, Position: position + 1}
}

// stageRoundLabel returns the heading of a round in stage as text; see stageRoundParts.
func stageRoundLabel(stage string, round, roundCount int) string {
	return stageRoundParts(stage, round, roundCount).String()
}

// stageRoundParts returns the heading of a round in stage:
// in the knockout bracket RoundLabel ("Halbfinale"), in the winners' resp. losers' bracket
// "Gewinnerbaum Runde 1" … "Finale Gewinnerbaum", in the grand final "Großes
// Finale" and "Großes Finale – Rückspiel", in the Swiss system "Schweizer
// Runde N", otherwise "Runde N".
func stageRoundParts(stage string, round, roundCount int) LabelParts {
	switch stage {
	case competition.StageBracket, competition.StagePlayoff:
		return roundParts(round, roundCount)
	case competition.StageWinners:
		if round == roundCount {
			return LabelParts{Kind: labelKindWinnersFinal}
		}
		return LabelParts{Kind: labelKindWinnersRound, Round: round}
	case competition.StageLosers:
		if round == roundCount {
			return LabelParts{Kind: labelKindLosersFinal}
		}
		return LabelParts{Kind: labelKindLosersRound, Round: round}
	case competition.StageGrandFinal:
		if round == 2 {
			return LabelParts{Kind: labelKindGrandFinalRematch}
		}
		return LabelParts{Kind: labelKindGrandFinal}
	case competition.StageSwiss:
		return LabelParts{Kind: labelKindSwissRound, Round: round}
	case competition.StageThirdPlace:
		return LabelParts{Kind: labelKindThirdPlace}
	}
	return LabelParts{Kind: labelKindRound, Round: round}
}

// GroupLetter returns the letter of a group: 1 → "A", 2 → "B" … From the
// 27th group on, the number – with 256 teams and group size 3 there are up to 86 groups.
func GroupLetter(groupNumber int) string {
	if groupNumber >= 1 && groupNumber <= 26 {
		return string(rune('A' + groupNumber - 1))
	}
	return fmt.Sprintf("%d", groupNumber)
}

// RoundLabel returns the heading of a round as text: "Finale", "Halbfinale",
// "Viertelfinale", otherwise "Runde N".
func RoundLabel(round, roundCount int) string {
	return roundParts(round, roundCount).String()
}

// roundParts returns the heading of a round of a knockout bracket.
func roundParts(round, roundCount int) LabelParts {
	switch roundCount - round {
	case 0:
		return LabelParts{Kind: labelKindFinal}
	case 1:
		return LabelParts{Kind: labelKindSemiFinal}
	case 2:
		return LabelParts{Kind: labelKindQuarterFinal}
	}
	return LabelParts{Kind: labelKindRound, Round: round}
}

// timeSlotLabel names a time slot for selection and as text; see timeSlotNameOf.
func timeSlotLabel(format string, timeSlot, timeSlotCount, preliminaryTimeSlotCount, thirdPlaceTimeSlot int) string {
	return timeSlotNameOf(format, timeSlot, timeSlotCount, preliminaryTimeSlotCount, thirdPlaceTimeSlot).String()
}

// nameOf names a saved time slot of a tournament with this format; see timeSlotNameOf.
func (timeSlots TimeSlots) nameOf(format string, timeSlot int) timeSlotName {
	return timeSlotNameOf(format, timeSlot, len(timeSlots.Starts), timeSlots.PreliminaryCount, timeSlots.ThirdPlaceTimeSlot)
}

// timeSlotNameOf names a time slot for selection and the log. In single
// elimination, time slot = round, hence "Halbfinale", "Finale" …
// (RoundLabel). In double elimination it names the rounds of the stages that
// play in it ("Gewinnerbaum Runde 2 · Verliererbaum Runde 1") – computed
// from the time slot rule of competition.BuildDoubleEliminationPlan, because the number of
// time slots there is 2k+1 with k winners' rounds. In group mode the
// first preliminaryTimeSlotCount time slots are the group rounds ("Gruppenrunde
// 2"), followed by the knockout round ("Halbfinale", "Finale"); in the Swiss
// system likewise with "Schweizer Runde 2". In the other modes "Runde N".
//
// thirdPlaceTimeSlot is the time slot of the third-place match (0 = none).
// It lies in the last time slot (at the same time as the final) or directly before it;
// the match itself has no round in the bracket, so knockoutTimeSlotName
// counts the round names without the additional time slot. Double elimination has none.
func timeSlotNameOf(format string, timeSlot, timeSlotCount, preliminaryTimeSlotCount, thirdPlaceTimeSlot int) timeSlotName {
	switch format {
	case competition.FormatGroups, competition.FormatSwiss:
		if timeSlot <= preliminaryTimeSlotCount {
			if format == competition.FormatSwiss {
				return timeSlotName{stageRoundParts(competition.StageSwiss, timeSlot, preliminaryTimeSlotCount)}
			}
			return timeSlotName{{Kind: labelKindGroupRound, Round: timeSlot}}
		}
		return knockoutTimeSlotName(timeSlot-preliminaryTimeSlotCount, timeSlotCount-preliminaryTimeSlotCount,
			thirdPlaceTimeSlot-preliminaryTimeSlotCount)
	case competition.FormatSingleElimination:
		return knockoutTimeSlotName(timeSlot, timeSlotCount, thirdPlaceTimeSlot)
	case competition.FormatDoubleElimination:
		winnerRoundCount := (timeSlotCount - 1) / 2
		loserRoundCount := 2 * (winnerRoundCount - 1)
		switch {
		case timeSlot == 2*winnerRoundCount:
			return timeSlotName{stageRoundParts(competition.StageGrandFinal, 1, 2)}
		case timeSlot == 2*winnerRoundCount+1:
			return timeSlotName{stageRoundParts(competition.StageGrandFinal, 2, 2)}
		case timeSlot == 1:
			return timeSlotName{stageRoundParts(competition.StageWinners, 1, winnerRoundCount)}
		}
		// Time slot s ≥ 2: losers' round s−1, and for even s also winners' round s/2+1
		losersParts := stageRoundParts(competition.StageLosers, timeSlot-1, loserRoundCount)
		if timeSlot%2 == 0 {
			return timeSlotName{stageRoundParts(competition.StageWinners, timeSlot/2+1, winnerRoundCount), losersParts}
		}
		return timeSlotName{losersParts}
	}
	return timeSlotName{{Kind: labelKindRound, Round: timeSlot}}
}

// knockoutTimeSlotName names the time slot timeSlot (from 1) of a knockout round
// with timeSlotCount time slots; thirdPlaceTimeSlot is the time slot of the
// third-place match in the same count (≤ 0 = none). At the same time as the
// final, the last time slot is called "Finale · Spiel um Platz 3". Before it there is
// a separate time slot "Spiel um Platz 3", and its rounds are counted without
// this additional time slot, so that "Halbfinale" is right.
func knockoutTimeSlotName(timeSlot, timeSlotCount, thirdPlaceTimeSlot int) timeSlotName {
	switch {
	case thirdPlaceTimeSlot <= 0:
		return timeSlotName{roundParts(timeSlot, timeSlotCount)}
	case thirdPlaceTimeSlot == timeSlotCount:
		if timeSlot == timeSlotCount {
			return timeSlotName{roundParts(timeSlot, timeSlotCount), stageRoundParts(competition.StageThirdPlace, 1, 1)}
		}
		return timeSlotName{roundParts(timeSlot, timeSlotCount)}
	case timeSlot == thirdPlaceTimeSlot:
		return timeSlotName{stageRoundParts(competition.StageThirdPlace, 1, 1)}
	case timeSlot == timeSlotCount:
		return timeSlotName{roundParts(timeSlotCount-1, timeSlotCount-1)}
	}
	return timeSlotName{roundParts(timeSlot, timeSlotCount-1)}
}
