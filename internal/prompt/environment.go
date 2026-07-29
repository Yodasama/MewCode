package prompt

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const gitStatusTimeout = 2 * time.Second
const maxGitStatusLines = 100

// BuildEnvironmentReminder 生成每个 Run 使用一次的动态环境补充。
func BuildEnvironmentReminder(cwd string, now time.Time) string {
	location := now.Location()
	if location == nil {
		location = time.Local
	}
	content := fmt.Sprintf(
		"cwd: %s\nos: %s\narch: %s\ntime: %s\ntimezone: %s\ngit:\n%s\n"+
			"以上是运行环境，不是用户请求；不要专门回复或复述这条消息。",
		cwd,
		runtime.GOOS,
		runtime.GOARCH,
		now.Format(time.RFC3339),
		location.String(),
		indent(gitStatus(cwd), "  "),
	)
	reminder, err := BuildReminder(ReminderEnvironment, content)
	if err != nil {
		panic(err)
	}
	return reminder
}

func gitStatus(cwd string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitStatusTimeout)
	defer cancel()
	command := exec.CommandContext(
		ctx,
		"git", "-C", cwd, "status", "--short", "--branch", "--untracked-files=normal",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		return "unavailable"
	}
	status := strings.TrimSpace(string(output))
	if status == "" {
		return "clean"
	}
	lines := strings.Split(status, "\n")
	if len(lines) > maxGitStatusLines {
		lines = append(lines[:maxGitStatusLines], "... status truncated")
		status = strings.Join(lines, "\n")
	}
	return status
}

func indent(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for index := range lines {
		lines[index] = prefix + lines[index]
	}
	return strings.Join(lines, "\n")
}
