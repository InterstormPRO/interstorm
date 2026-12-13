package handler

import (
	"testing"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/executor"
)

// TestClaimsFile covers the "said it, did it" check in both languages a reply
// arrives in. It is a heuristic on purpose — the banner it produces is worded as
// "the file did not arrive", never as an accusation — so what the test pins down
// is that an ordinary answer with no file talk never triggers it.
func TestClaimsFile(t *testing.T) {
	claims := []string{
		"Готово, файл report.xlsx прикреплён к ответу.",
		"Я создал таблицу с результатами.",
		"Документ сохранён как обзор.docx.",
		"Презентация готова — смотрите presentation.pptx.",
		"Done — here is the chart chart.png you asked for.",
		"I created a spreadsheet for you.",
		"The report has been generated as a PDF document.",
	}
	for _, text := range claims {
		if !claimsFile(text) {
			t.Errorf("a reply promising a file should be recognised: %q", text)
		}
	}

	quiet := []string{
		"",
		"Сегодня в берлине 18 градусов.",
		"The capital of France is Paris.",
		"I checked the code and the function is correct.",
	}
	for _, text := range quiet {
		if claimsFile(text) {
			t.Errorf("an answer about something else must not raise the banner: %q", text)
		}
	}
}

// TestArtifactsProblem checks which reason the reader is told, and in particular
// that a turn with nothing to report stays silent: an ordinary text answer must
// not grow a red banner.
func TestArtifactsProblem(t *testing.T) {
	skippedLarge := []executor.SkippedArtifact{{Name: "dump.iso", Size: 40 << 20, Why: executor.SkipTooLarge}}
	skippedCount := []executor.SkippedArtifact{{Name: "part-13.csv", Size: 1 << 20, Why: executor.SkipOverLimit}}
	skippedUnreadable := []executor.SkippedArtifact{{Name: "report.docx", Size: 1 << 20, Why: executor.SkipUnreadable}}

	cases := []struct {
		name          string
		attached      int
		skipped       []executor.SkippedArtifact
		listingFailed bool
		runFailed     bool
		reply         string
		want          string
	}{
		{
			name:     "a turn that delivered its file",
			attached: 1,
			want:     "",
		},
		{
			name:     "an ordinary text answer",
			attached: 0,
			reply:    "Paris.",
			want:     "",
		},
		{
			name:      "a failed turn that delivered nothing",
			runFailed: true,
			reply:     "Готово, файл report.xlsx.",
			want:      artifactProblemTurnFailed,
		},
		{
			name:          "a workspace that could not be listed",
			listingFailed: true,
			want:          artifactProblemCollectionFailed,
		},
		{
			name:     "a candidate left behind for being too big",
			skipped:  skippedLarge,
			attached: 1,
			want:     artifactProblemSkippedTooLarge,
		},
		{
			name:    "more files than one turn may attach",
			skipped: skippedCount,
			want:    artifactProblemSkippedOverLimit,
		},
		{
			name:    "a file that could not be read out",
			skipped: skippedUnreadable,
			want:    artifactProblemCollectionFailed,
		},
		{
			name:     "a promise with nothing behind it",
			reply:    "Готово, файл report.xlsx прикреплён.",
			attached: 0,
			want:     artifactProblemClaimedNoFile,
		},
		{
			name:      "a failed turn leads with the failure",
			skipped:   skippedCount,
			runFailed: true,
			reply:     "файл готов",
			want:      artifactProblemTurnFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := artifactsProblem(tc.attached, tc.skipped, tc.listingFailed, tc.runFailed, tc.reply)
			if got != tc.want {
				t.Fatalf("artifactsProblem() = %q, want %q", got, tc.want)
			}
		})
	}
}
