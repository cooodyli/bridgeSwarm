package watch

import (
	"hash/fnv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	colorCoordGold = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#F59E0B"}
	colorCoordBg   = lipgloss.AdaptiveColor{Light: "#FFFBEB", Dark: "#261F10"}

	colorWorking = lipgloss.AdaptiveColor{Light: "#047857", Dark: "#34D399"}
	colorDone    = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"}
	colorWaiting = lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"}
	colorKilled  = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}

	colorBorder       = lipgloss.AdaptiveColor{Light: "#D4D4D8", Dark: "#3F3F46"}
	colorBorderStrong = lipgloss.AdaptiveColor{Light: "#A1A1AA", Dark: "#71717A"}
	colorMuted        = lipgloss.AdaptiveColor{Light: "#71717A", Dark: "#A1A1AA"}
	colorSubtle       = lipgloss.AdaptiveColor{Light: "#52525B", Dark: "#D4D4D8"}
	colorText         = lipgloss.AdaptiveColor{Light: "#18181B", Dark: "#F4F4F5"}
	colorAccent       = lipgloss.AdaptiveColor{Light: "#4F46E5", Dark: "#818CF8"}
	colorTabActiveBg  = lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#252936"}
	colorTabActiveBar = lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#60A5FA"}
	colorLogoCyan     = lipgloss.AdaptiveColor{Light: "#0284C7", Dark: "#38BDF8"}
	colorTelemetryLbl = lipgloss.AdaptiveColor{Light: "#0284C7", Dark: "#7DD3FC"}
	colorPercentVio   = lipgloss.AdaptiveColor{Light: "#7C3AED", Dark: "#C4B5FD"}
	colorReplay       = lipgloss.AdaptiveColor{Light: "#0369A1", Dark: "#38BDF8"}
	colorPaused       = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}

	colorSpokeIdle = lipgloss.AdaptiveColor{Light: "#A1A1AA", Dark: "#52525B"}
	colorPeerArc   = lipgloss.AdaptiveColor{Light: "#6366F1", Dark: "#818CF8"}
	colorPulse     = lipgloss.AdaptiveColor{Light: "#D97706", Dark: "#FBBF24"}

	colorJSONKey = lipgloss.AdaptiveColor{Light: "#4338CA", Dark: "#93C5FD"}
	colorJSONStr = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#86EFAC"}
	colorJSONNum = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FDE68A"}

	memberPalette = []lipgloss.AdaptiveColor{
		{Light: "#4338CA", Dark: "#818CF8"}, // indigo
		{Light: "#0F766E", Dark: "#2DD4BF"}, // teal
		{Light: "#BE123C", Dark: "#FB7185"}, // rose
		{Light: "#0369A1", Dark: "#38BDF8"}, // sky
		{Light: "#7E22CE", Dark: "#C084FC"}, // violet
		{Light: "#C2410C", Dark: "#FB923C"}, // orange
		{Light: "#047857", Dark: "#34D399"}, // emerald
		{Light: "#A21CAF", Dark: "#E879F9"}, // fuchsia
	}

	spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧"}
)

func memberColor(name string, isCoordinator bool) lipgloss.AdaptiveColor {
	if isCoordinator || strings.EqualFold(name, "coordinator") {
		return colorCoordGold
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(name))))
	return memberPalette[int(h.Sum32())%len(memberPalette)]
}

var (
	styleTitle = lipgloss.NewStyle().Bold(true).Foreground(colorText)
	styleMuted = lipgloss.NewStyle().Foreground(colorMuted)
	styleSub   = lipgloss.NewStyle().Foreground(colorSubtle)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorText).
			Background(colorTabActiveBg).
			Padding(0, 2)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 2)

	styleSubTabActive = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorTabActiveBar).
				Background(colorTabActiveBg).
				Padding(0, 2)

	styleSubTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 2)

	styleLiveBadge = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorWorking)

	styleReplayBadge = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorReplay)

	stylePausedBadge = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorPaused)

	styleStallBadge = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPaused)

	styleDoneBadge = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorDone)

	styleWorkingText = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorWorking)

	styleWaitingText = lipgloss.NewStyle().
				Foreground(colorWaiting)

	styleKilledText = lipgloss.NewStyle().
			Foreground(colorKilled)

	styleGoalCard = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1)

	styleTickerCard = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1)

	styleCoordBubble = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorCoordGold).
				Padding(0, 1)

	styleWorkerBubble = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorBorder).
				Padding(0, 1)

	styleFooter = lipgloss.NewStyle().
			Foreground(colorMuted)
)

func formatModelShort(model string) string {
	m := strings.TrimSpace(model)
	if m == "" {
		return ""
	}
	if idx := strings.Index(m, "/"); idx >= 0 && idx+1 < len(m) {
		m = m[idx+1:]
	}
	return m
}
