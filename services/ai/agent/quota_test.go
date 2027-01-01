package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/llm"
)

// fakeQuota returns a scripted level per call and records what was metered.
type fakeQuota struct {
	checkLevel  QuotaLevel
	checkErr    error
	recordLevel []QuotaLevel // consumed one per Record call; last repeats
	recordErr   error
	checks      int
	recorded    []llm.Usage
}

func (q *fakeQuota) Check(context.Context) (QuotaLevel, error) {
	q.checks++
	return q.checkLevel, q.checkErr
}

func (q *fakeQuota) Record(_ context.Context, u llm.Usage) (QuotaLevel, error) {
	q.recorded = append(q.recorded, u)
	if q.recordErr != nil {
		return QuotaOK, q.recordErr
	}
	if len(q.recordLevel) == 0 {
		return QuotaOK, nil
	}
	i := len(q.recorded) - 1
	if i >= len(q.recordLevel) {
		i = len(q.recordLevel) - 1
	}
	return q.recordLevel[i], nil
}

func TestRun_stopsBeforeAnyModelCallWhenDailyHardLimitAlreadyReached(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{final("never", llm.Usage{})}}
	cfg := newConfig(client, &recordingRunner{})
	cfg.Quota = &fakeQuota{checkLevel: QuotaHard}

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("err = %v, want ErrDailyLimitExceeded", err)
	}
	if len(client.requests) != 0 || res.Steps != 0 {
		t.Fatalf("model was called despite the hard limit: requests=%d steps=%d", len(client.requests), res.Steps)
	}
}

func TestRun_failsClosedWhenQuotaCheckFails(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{final("never", llm.Usage{})}}
	cfg := newConfig(client, &recordingRunner{})
	cfg.Quota = &fakeQuota{checkErr: errors.New("db down")}

	// Act
	_, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if err == nil || errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("err = %v, want a plain quota error", err)
	}
	if len(client.requests) != 0 {
		t.Fatal("model was called although the quota could not be checked")
	}
}

func TestRun_recordsUsageOfEveryStep(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 10, OutputTokens: 2}, toolCall("c1", "GetBuild")),
		final("cause", llm.Usage{InputTokens: 20, OutputTokens: 3}),
	}}
	quota := &fakeQuota{}
	cfg := newConfig(client, &recordingRunner{result: "ok"})
	cfg.Quota = quota

	// Act
	_, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := []llm.Usage{{InputTokens: 10, OutputTokens: 2}, {InputTokens: 20, OutputTokens: 3}}
	if len(quota.recorded) != 2 || quota.recorded[0] != want[0] || quota.recorded[1] != want[1] {
		t.Fatalf("recorded = %+v, want %+v", quota.recorded, want)
	}
}

func TestRun_doesNotRunToolsOnceHardLimitIsHitMidRun(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 10, OutputTokens: 2}, toolCall("c1", "GetBuild")),
		final("never", llm.Usage{}),
	}}
	runner := &recordingRunner{result: "ok"}
	cfg := newConfig(client, runner)
	cfg.Quota = &fakeQuota{recordLevel: []QuotaLevel{QuotaHard}}

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("err = %v, want ErrDailyLimitExceeded", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("tools ran after the hard limit: %v", runner.calls)
	}
	if res.Usage.Total() != 12 {
		t.Fatalf("partial usage not reported: %+v", res.Usage)
	}
}

func TestRun_returnsFinalAnswerEvenWhenItCrossesTheHardLimit(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{final("cause", llm.Usage{InputTokens: 5, OutputTokens: 5})}}
	cfg := newConfig(client, &recordingRunner{})
	cfg.Quota = &fakeQuota{recordLevel: []QuotaLevel{QuotaHard}}

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if err != nil || res.Text != "cause" {
		t.Fatalf("got (%+v, %v), want the answer without error", res, err)
	}
}

func TestRun_reportsSoftLimitAndKeepsRunning(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 10}, toolCall("c1", "GetBuild")),
		final("cause", llm.Usage{InputTokens: 10}),
	}}
	runner := &recordingRunner{result: "ok"}
	cfg := newConfig(client, runner)
	cfg.Quota = &fakeQuota{recordLevel: []QuotaLevel{QuotaSoft}}

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if err != nil || res.Text != "cause" {
		t.Fatalf("got (%+v, %v)", res, err)
	}
	if !res.SoftLimitReached {
		t.Fatal("SoftLimitReached = false")
	}
	if len(runner.calls) != 1 {
		t.Fatalf("soft limit must not stop tools, calls=%v", runner.calls)
	}
}

func TestRun_failsClosedWhenRecordingUsageFails(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 10}, toolCall("c1", "GetBuild")),
	}}
	runner := &recordingRunner{result: "ok"}
	cfg := newConfig(client, runner)
	cfg.Quota = &fakeQuota{recordErr: errors.New("db down")}

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if err == nil || errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("err = %v, want a plain quota error", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("tools ran although usage could not be recorded: %v", runner.calls)
	}
	if res == nil || res.Usage.Total() != 10 {
		t.Fatalf("partial usage not reported: %+v", res)
	}
}
