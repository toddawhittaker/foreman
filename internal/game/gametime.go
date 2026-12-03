package game

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrTimeReply is returned for a /time reply that is not in the form the
// game prints.
var ErrTimeReply = errors.New("unrecognised /time reply")

// The game prints the play time as a list of parts in the order hours,
// minutes, seconds, each at most once, with zero parts left out (SPEC 8.15).
// The parts are joined with ", " and the last with " and", as in "1 hour,
// 1 minute and 10 seconds"; a count of one takes the singular. The hour count
// is capped at seven digits so the sum in whole seconds fits an int64; the
// total is then checked against the largest duration before converting.
var timePart = regexp.MustCompile(`^([0-9]{1,7}) (hour|minute|second)(s?)$`)

// maxDurationSeconds is the largest whole number of seconds a time.Duration
// holds.
const maxDurationSeconds = math.MaxInt64 / int64(time.Second)

// timeUnits is the order the parts must come in.
var timeUnits = []string{"hour", "minute", "second"}

// ParseTimeReply reads the reply of the game's plain /time command, such as
// "276 hours and 40 minutes", as a duration (SPEC 8.15). It refuses any form
// it does not know rather than guess. A map at tick 0 answers with nothing,
// which is zero.
func ParseTimeReply(reply string) (time.Duration, error) {
	text := strings.TrimSpace(reply)
	if text == "" {
		return 0, nil
	}
	if strings.Count(text, " and ") > 1 {
		return 0, ErrTimeReply
	}
	parts := []string{text}
	if head, last, found := strings.Cut(text, " and "); found {
		parts = append(strings.Split(head, ", "), last)
	}
	var seconds int64 // whole seconds; seven-digit hours cannot overflow it
	next := 0         // the earliest unit still allowed, as an index into timeUnits
	for _, part := range parts {
		m := timePart.FindStringSubmatch(part)
		if m == nil {
			return 0, ErrTimeReply
		}
		value, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, ErrTimeReply
		}
		unit := indexFrom(timeUnits, m[2], next)
		if unit < 0 {
			return 0, ErrTimeReply // out of order, or repeated
		}
		if (value == 1) != (m[3] == "") {
			return 0, ErrTimeReply // singular for one, plural otherwise
		}
		switch unit {
		case 0:
			seconds += int64(value) * 3600
		case 1:
			if value >= 60 {
				return 0, ErrTimeReply
			}
			seconds += int64(value) * 60
		case 2:
			if value >= 60 {
				return 0, ErrTimeReply
			}
			seconds += int64(value)
		}
		next = unit + 1
	}
	if seconds > maxDurationSeconds {
		return 0, ErrTimeReply // would wrap to a wrong duration
	}
	return time.Duration(seconds) * time.Second, nil
}

// indexFrom returns the index of word in units at or after from, or -1.
func indexFrom(units []string, word string, from int) int {
	for i := from; i < len(units); i++ {
		if units[i] == word {
			return i
		}
	}
	return -1
}
