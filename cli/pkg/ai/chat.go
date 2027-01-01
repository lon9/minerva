package ai

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	sdkai "github.com/lon9/minerva/sdk/go/ai"
)

// maxChatLine bounds one typed question; the server caps a message at 16KiB.
const maxChatLine = 16 * 1024

type chatRow struct {
	Text         string `json:"text" yaml:"text"`
	InputTokens  int64  `json:"inputTokens" yaml:"inputTokens"`
	OutputTokens int64  `json:"outputTokens" yaml:"outputTokens"`
}

func newChatCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "chat [question...]",
		Short: "Ask the AI about a Project's resources (read-only)",
		Long: "Ask a question and get an answer built from read-only tools run with your own permissions. With a\n" +
			"question as arguments it answers once; without one it reads questions from standard input, one per\n" +
			"line, and keeps the conversation for follow-ups. Nothing is stored on the server: the history lives\n" +
			"only in this process. Each answer counts against the Project's daily token limit. Tool names are\n" +
			"printed to standard error as they run.",
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			session := &chatSession{cmd: cmd, client: client.AI, project: project, format: format, errOut: f.IOStreams.ErrOut}
			if len(args) > 0 {
				return session.ask(strings.Join(args, " "))
			}
			scanner := bufio.NewScanner(f.IOStreams.In)
			scanner.Buffer(make([]byte, 0, 4096), maxChatLine)
			for scanner.Scan() {
				question := strings.TrimSpace(scanner.Text())
				if question == "" {
					continue
				}
				if err := session.ask(question); err != nil {
					return err
				}
			}
			return scanner.Err()
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

// chatSession holds the conversation so far; the server is stateless.
type chatSession struct {
	cmd     *cobra.Command
	client  *sdkai.Client
	project string
	format  cmdutil.Format
	errOut  io.Writer
	history []*aiv1.ChatMessage
}

func (s *chatSession) ask(question string) error {
	messages := append(append([]*aiv1.ChatMessage(nil), s.history...),
		&aiv1.ChatMessage{Role: aiv1.ChatRole_CHAT_ROLE_USER, Text: question})

	var done *aiv1.ChatDone
	for ev, err := range s.client.Chat(s.cmd.Context(), s.project, messages) {
		if err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(s.cmd))
		}
		switch e := ev.Event.(type) {
		case *aiv1.ChatEvent_ToolCall:
			fmt.Fprintf(s.errOut, "-> %s\n", e.ToolCall.Tool)
		case *aiv1.ChatEvent_ToolResult:
			if e.ToolResult.IsError {
				fmt.Fprintf(s.errOut, "   %s failed\n", e.ToolResult.Tool)
			}
		case *aiv1.ChatEvent_Done:
			done = e.Done
		}
	}
	if done == nil {
		return errors.New("the AI service ended the chat without an answer")
	}
	s.history = append(messages, &aiv1.ChatMessage{Role: aiv1.ChatRole_CHAT_ROLE_ASSISTANT, Text: done.Text})

	if s.format != cmdutil.FormatTable {
		return cmdutil.PrintStreamItem(s.cmd, chatRow{
			Text: done.Text, InputTokens: done.InputTokens, OutputTokens: done.OutputTokens,
		}, nil)
	}
	fmt.Fprintln(s.cmd.OutOrStdout(), done.Text)
	return nil
}
