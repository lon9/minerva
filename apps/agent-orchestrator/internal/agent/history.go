package agent

import (
	"cmp"
	"slices"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

// The conversation is sent whole with every step, and a model takes only so much. Before it reaches that,
// the oldest results of tools are left out of it: the model can ask for them again. So are replies to finish
// about the work that a later one has taken the place of. The system message, the issue, the calls themselves,
// the latest of those replies, what was wrong with the arguments of a call, that nothing was changed and the
// replies to the other calls that would end the run stay.
const (
	leftOut = "[left out to keep the conversation within the model's limit. Run the command or read the file again if you need it.]"
	// A reply to finish cannot be asked for again.
	leftOutReply = "[an earlier reply to finish, left out to keep the conversation within the model's limit. There is a later reply to finish.]"
	// What is added is estimated high and what is taken away low: a token is about three or four bytes of
	// code or English, and fewer of some other languages.
	bytesPerTokenAdded = 2
	bytesPerTokenSaved = 4
)

// oldResult is where a result is in the conversation, and what takes its place if it is left out.
type oldResult struct {
	at          int
	placeholder string
}

// conversation is what the model is sent, and an estimate of its size.
type conversation struct {
	messages []llm.Message
	// old are the results that can still be left out, the oldest first.
	old []oldResult
	// finished is the latest reply to finish about the work, which says what is still to be corrected, or nil.
	finished *oldResult
	// shown is how many of the messages the model has been sent.
	shown int
	// used is what the last request and its reply took, and added the bytes of what has come since.
	used, added int
}

func (c *conversation) add(message llm.Message) {
	c.messages = append(c.messages, message)
	c.added += len(message.Content)
}

// result adds what a tool gave back.
func (c *conversation) result(callID, content string) {
	c.canLeaveOut(oldResult{len(c.messages), leftOut})
	c.add(toolMessage(callID, content))
}

// finishReply adds why the work was not accepted. The reply before it can be left out from now on.
func (c *conversation) finishReply(callID, problem string) {
	if c.finished != nil {
		c.canLeaveOut(*c.finished)
	}
	c.finished = &oldResult{len(c.messages), leftOutReply}
	c.add(toolMessage(callID, problem))
}

// canLeaveOut keeps old in the order of the conversation: a reply to finish joins it after results that
// came later.
func (c *conversation) canLeaveOut(result oldResult) {
	i, _ := slices.BinarySearchFunc(c.old, result.at, func(r oldResult, at int) int { return cmp.Compare(r.at, at) })
	c.old = slices.Insert(c.old, i, result)
}

// reply adds the model's answer to everything so far, which took total tokens with it.
func (c *conversation) reply(message llm.Message, total int) {
	c.shown = len(c.messages)
	c.messages = append(c.messages, message)
	c.used, c.added = total, 0
}

// tokens estimates the next request.
func (c *conversation) tokens() int { return c.used + c.added/bytesPerTokenAdded }

// fit leaves old results out if the next request comes near the limit, down to well below it, so that the
// start of the conversation changes seldom and a provider's cache of it stays good. A result the model has
// not seen is kept. It returns how many were left out.
func (c *conversation) fit(limit int) int {
	if c.tokens() <= limit/4*3 {
		return 0
	}
	// Earlier requests may still be held by whoever was given them.
	c.messages = slices.Clone(c.messages)
	left := 0
	for len(c.old) > 0 && c.old[0].at < c.shown && c.tokens() > limit/2 {
		next := c.old[0]
		c.old = c.old[1:]
		saved := len(c.messages[next.at].Content) - len(next.placeholder)
		if saved <= 0 {
			continue
		}
		c.messages[next.at].Content = next.placeholder
		c.used = max(c.used-saved/bytesPerTokenSaved, 0)
		left++
	}
	return left
}
