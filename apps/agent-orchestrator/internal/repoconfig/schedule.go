package repoconfig

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxSchedules     = 10
	maxScheduleBytes = 16 << 10
)

var scheduleName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)

// weekdays are in the order of time.Weekday.
var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Schedule is work that begins again and again, at a time of the day in UTC.
type Schedule struct {
	Name  string
	Issue string
	// hour and minute are the time of the day, and days the weekdays, sorted, or nil for every day.
	hour, minute int
	days         []time.Weekday
}

// When is the time in one form, whatever way it was written.
func (s Schedule) When() string {
	at := fmt.Sprintf("%02d:%02d", s.hour, s.minute)
	for _, day := range s.days {
		at += " " + weekdays[day]
	}
	return at
}

// Last is the latest time, up to now, that the work was to begin at.
func (s Schedule) Last(now time.Time) time.Time {
	now = now.UTC()
	for back := 0; ; back++ {
		at := time.Date(now.Year(), now.Month(), now.Day()-back, s.hour, s.minute, 0, 0, time.UTC)
		if !at.After(now) && (len(s.days) == 0 || slices.Contains(s.days, at.Weekday())) {
			return at
		}
	}
}

type scheduleEntry struct {
	Name  string    `yaml:"name"`
	At    string    `yaml:"at"`
	Days  *[]string `yaml:"days"`
	Issue string    `yaml:"issue"`
}

func readSchedules(entries []scheduleEntry) ([]Schedule, error) {
	if len(entries) > maxSchedules {
		return nil, fmt.Errorf("there may be at most %d schedules", maxSchedules)
	}
	var schedules []Schedule
	names := map[string]bool{}
	for i, entry := range entries {
		if !scheduleName.MatchString(entry.Name) || names[entry.Name] {
			return nil, fmt.Errorf("schedule %d needs a name of its own: lower-case letters, digits and -, at most 50, starting with a letter or digit", i+1)
		}
		names[entry.Name] = true
		schedule, err := entry.read()
		if err != nil {
			return nil, fmt.Errorf("schedule %q: %w", entry.Name, err)
		}
		schedules = append(schedules, schedule)
	}
	return schedules, nil
}

func (e scheduleEntry) read() (Schedule, error) {
	schedule := Schedule{Name: e.Name, Issue: strings.TrimSpace(e.Issue)}
	at, err := time.Parse("15:04", e.At)
	if err != nil || len(e.At) != len("15:04") {
		return Schedule{}, errors.New(`at must be a time of the day in UTC, such as "03:00"`)
	}
	schedule.hour, schedule.minute = at.Hour(), at.Minute()
	if e.Days != nil {
		if len(*e.Days) == 0 {
			return Schedule{}, errors.New("days is empty; leave it out for every day")
		}
		for _, name := range *e.Days {
			day := time.Weekday(slices.Index(weekdays, name))
			if day < 0 || slices.Contains(schedule.days, day) {
				return Schedule{}, fmt.Errorf("days must be of %s, each once", strings.Join(weekdays, ", "))
			}
			schedule.days = append(schedule.days, day)
		}
		slices.Sort(schedule.days)
	}
	if schedule.Issue == "" || len(schedule.Issue) > maxScheduleBytes || strings.ContainsRune(schedule.Issue, 0) {
		return Schedule{}, fmt.Errorf("issue must be a text of at most %d bytes", maxScheduleBytes)
	}
	return schedule, nil
}
