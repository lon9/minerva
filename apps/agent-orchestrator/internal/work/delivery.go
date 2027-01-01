package work

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

const (
	// deliveryTimeout bounds the writing of one comment. The store does not hand the same one out again
	// before that.
	deliveryTimeout = time.Minute
	// maxDeliveries bounds how many comments are written before it is looked for work again.
	maxDeliveries = 10
	// repliesInterval is how often it is looked for replies to the questions, and repliesTimeout bounds one look.
	repliesInterval = 2 * time.Minute
	repliesTimeout  = time.Minute
	// maxIssueFailures ends a round of comments or of replies: the hosting service is likely away.
	maxIssueFailures = 3
	// maxAnswerBytes is as much as the API accepts.
	maxAnswerBytes = 64 << 10
)

// DeliveryKind is what a comment on the work's issue is about.
type DeliveryKind string

const (
	DeliveryQuestion DeliveryKind = "question"
	// DeliveryResult is how the work ended.
	DeliveryResult DeliveryKind = "result"
	// DeliveryLimit is that no more changes can be requested.
	DeliveryLimit DeliveryKind = "limit"
)

// Delivery is a comment that is to be written on the issue that the work is for, or on its pull request if people
// requested changes there.
type Delivery struct {
	// ID is a random one.
	ID   string
	Kind DeliveryKind
	// Number is that of the question, or of the last revision, 0 if there is none.
	Number int
	Work   Work
	// Again says that it was handed out before, first at Time: it may be there.
	Again bool
	Time  time.Time
}

// OpenQuestion is a question that work waits for the answer of, and the comment that asks it.
type OpenQuestion struct {
	WorkID  string
	Number  int
	Issue   int
	Comment int64
	// Time is when it was looked up, by the store's clock.
	Time time.Time
}

// thread is the number of the issue or pull request that it is written on.
func (d Delivery) thread() int {
	for _, revision := range d.Work.Revisions {
		// The question that is open was asked for the last one.
		if d.Kind != DeliveryQuestion && revision.Number == d.Number || d.Kind == DeliveryQuestion && revision.Number == len(d.Work.Revisions) {
			return revision.PullRequest
		}
	}
	// What a part of a task comes to is told where the task was asked for.
	if d.Work.IssueNumber == 0 && d.Work.ParentIssue != 0 {
		return d.Work.ParentIssue
	}
	if d.Work.IssueNumber == 0 {
		// Work that came in another way is told on its pull request.
		return PullRequestNumber(d.Work.PullRequestURL)
	}
	return d.Work.IssueNumber
}

// comment is what the delivery says. The repository may be public: from the model it has only the question, and
// Work.Error, which can repeat what the issue, the model or a command said, is not in it.
func (d Delivery) comment() codehost.Comment {
	comment := codehost.Comment{ID: d.ID, Issue: d.thread(), Again: d.Again, Time: d.Time}
	if d.Kind == DeliveryQuestion {
		for _, asked := range d.Work.Questions {
			if asked.Number == d.Number {
				comment.Quote = asked.Text
			}
		}
		comment.Lead = "To go on with this, agent-orchestrator needs an answer. A model wrote the question:"
		comment.Text = fmt.Sprintf("To answer, write a comment here until %s. The next comments of people who may write to this repository are taken as the answer, whatever they say. "+
			"They are given to the model: do not write a secret.\n\n"+
			"Without an answer the work ends. (Work `%s`, question %d of at most %d.)",
			d.Work.Deadline.UTC().Format("2006-01-02 15:04 UTC"), d.Work.ID, d.Number, MaxQuestions)
		return comment
	}
	switch {
	case d.Kind == DeliveryLimit:
		comment.Lead = fmt.Sprintf("agent-orchestrator does not make the changes requested last: it has changed this pull request %d times on request, and stops there. "+
			"A person can go on with the branch.", MaxRevisions)
	case d.Number > 0:
		comment.Lead = d.Work.revised()
	default:
		comment.Lead = d.Work.result()
	}
	comment.Text = fmt.Sprintf("Work `%s`: `GET /works/%s` tells more.", d.Work.ID, d.Work.ID)
	return comment
}

// result tells how the work ended.
func (w Work) result() string {
	if len(w.Parts) > 0 {
		return w.splitResult()
	}
	if w.AutoMerged {
		return fmt.Sprintf("The change is merged: %s\n\n%s", w.PullRequestURL, w.CI.sentence())
	}
	if w.State != StateFailed {
		return fmt.Sprintf("The change is in a pull request: %s\n\n%s%s", w.PullRequestURL, w.CI.sentence(), w.MergeNote.told())
	}
	text := fmt.Sprintf("agent-orchestrator has given this issue up: %s (`%s`).", failureReason(w.FailureCode), w.FailureCode)
	if w.PullRequestURL != "" {
		return text + fmt.Sprintf("\n\nIts pull request is still there: %s\n\n"+
			"A person can go on with it. To have the issue begun again instead, close the pull request, take the label off this issue and put it on again.", w.PullRequestURL)
	}
	return text + "\n\nTo have it begun again, take the label off this issue and put it on again."
}

// splitResult tells how a task that was split ended.
func (w Work) splitResult() string {
	var parts strings.Builder
	for _, part := range w.Parts {
		if part.PullRequestURL != "" {
			state := "not merged"
			if part.Merged {
				state = "merged"
			}
			fmt.Fprintf(&parts, "\n- %s (%s)", part.PullRequestURL, state)
		}
	}
	if w.State == StateSucceeded {
		return "The task was split into parts, and they are all done. Close this issue if nothing is missing." + parts.String()
	}
	return fmt.Sprintf("agent-orchestrator has given this task up, which it had split into parts: %s (`%s`).%s",
		failureReason(w.FailureCode), w.FailureCode, parts.String())
}

// revised tells what became of the changes that were requested last.
func (w Work) revised() string {
	switch {
	case w.CI == CISuperseded:
		return "Somebody else has changed the branch: agent-orchestrator leaves the requested changes to them."
	case w.State != StateFailed:
		return "The requested changes are made: please review again.\n\n" + w.CI.sentence() + w.MergeNote.told()
	}
	return fmt.Sprintf("agent-orchestrator did not get the requested changes done: %s (`%s`). What it has pushed is in this pull request.\n\n"+
		"To have it try again, request changes again and say what is missing. A person can also go on with the branch.",
		failureReason(w.FailureCode), w.FailureCode)
}

func (c CI) sentence() string {
	switch c {
	case CIPassed:
		return "CI passed."
	case CIFailed:
		return "CI failed."
	case CINone:
		return "Nothing ran in CI."
	case CINotRun:
		return "CI did not run, or was stopped."
	case CIUnreadable:
		return "What CI says is not known: the token may not read it."
	case CITimedOut:
		return "CI did not finish in time."
	case CISuperseded:
		return "Somebody else has changed its branch, and goes on with it."
	}
	return "What CI says is not known."
}

// failureReason explains a failure code.
func failureReason(code string) string {
	switch code {
	case FailureStepLimit, FailureTokenLimit, FailureTimeLimit, FailureContextLimit:
		return "it reached a limit"
	case FailureChecksFailed:
		return "the repository's checks still failed after the corrections"
	case FailureCheckNotRun:
		return "a check of the repository could not be run"
	case FailureRefused:
		return "the change held something that is not allowed"
	case FailureNoChanges:
		return "the agent changed nothing"
	case FailureBranchTaken:
		return "its branch holds a commit that is not its own"
	case FailureCIFailed:
		return "CI still failed after the corrections"
	case FailureNoAnswer:
		return "nobody answered the question in time"
	case FailureOutage:
		return "a service was away for too long"
	case FailureCredential:
		return "a credential was not accepted"
	case FailureStopped:
		return "the application stopped during each run"
	case FailurePartClosed:
		return "a person closed the pull request of a part, or canceled a part"
	case FailurePartsLeft:
		return "something is left after all the parts that may be made"
	case FailurePartFailed:
		return "a part was not merged, and what is left could not be found out"
	}
	return "it failed"
}

// deliver writes the comments that are due. One that cannot be written is tried again later.
func (m *Manager) deliver() {
	failed := 0
	for range maxDeliveries {
		m.alive(idleGrace)
		var due Delivery
		var found bool
		err := m.within(storeTimeout, func(ctx context.Context) (err error) {
			due, found, err = m.store.NextDelivery(ctx)
			return err
		})
		m.warn("look for comments to write", err)
		if err != nil || !found {
			return
		}
		log := slog.With("work", due.Work.ID, "issue", due.thread(), "kind", due.Kind)
		var id int64
		err = m.within(deliveryTimeout, func(ctx context.Context) (err error) {
			id, err = m.runner.Comment(ctx, due.comment())
			return err
		})
		switch {
		case errors.Is(err, codehost.ErrIssueGone):
			log.Warn("the issue of the work is gone: it is not told there")
			id = 0
		case err != nil:
			m.warn("write a comment on an issue", err)
			if failed++; failed >= maxIssueFailures {
				return
			}
			continue
		default:
			log.Info("commented on an issue")
		}
		// If this fails, the comment is found when it is tried again.
		m.warn("record a comment", m.within(storeTimeout, func(ctx context.Context) error {
			return m.store.Delivered(ctx, due.ID, id)
		}))
	}
}

// hear takes the replies on the issues as answers to the questions there.
func (m *Manager) hear() {
	var open []OpenQuestion
	m.warn("look for open questions", m.within(storeTimeout, func(ctx context.Context) (err error) {
		open, err = m.store.OpenQuestions(ctx)
		return err
	}))
	if len(open) == 0 {
		return
	}
	first := m.hearFrom % len(open)
	failed := 0
	for i, question := range slices.Concat(open[first:], open[:first]) {
		m.alive(idleGrace)
		var replies []codehost.Reply
		if err := m.within(repliesTimeout, func(ctx context.Context) (err error) {
			replies, err = m.runner.Replies(ctx, question.Issue, question.Comment)
			return err
		}); err != nil {
			m.warn("look for replies", err)
			if failed++; failed >= maxIssueFailures {
				// The rest comes first the next time: it may be only these.
				m.hearFrom = first + i + 1
				return
			}
			continue
		}
		if len(replies) == 0 {
			m.warn("record that there is no reply", m.within(storeTimeout, func(ctx context.Context) error {
				return m.store.Heard(ctx, question)
			}))
			continue
		}
		answer, by := answerOf(replies)
		err := m.within(storeTimeout, func(ctx context.Context) error {
			_, err := m.Answer(ctx, question.WorkID, question.Number, answer, by)
			return err
		})
		// A person may have used the API meanwhile.
		if !errors.Is(err, ErrNoQuestion) {
			m.warn("store an answer", err)
		}
	}
}

// answerOf makes one answer of the replies: people often write more than one.
func answerOf(replies []codehost.Reply) (answer, by string) {
	var texts, people []string
	for _, reply := range replies {
		texts = append(texts, reply.Text)
		if person := "github:" + reply.By; !slices.Contains(people, person) {
			people = append(people, person)
		}
	}
	answer = strings.Join(texts, "\n\n")
	return strings.ToValidUTF8(answer[:min(len(answer), maxAnswerBytes)], ""), strings.Join(people, ", ")
}
