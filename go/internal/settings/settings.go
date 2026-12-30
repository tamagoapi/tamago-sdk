package settings

import "time"

type Settings struct {
	Address    string
	TimeLimit  time.Duration
	RulesEvery time.Duration
}
