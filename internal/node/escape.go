package node

import "github.com/wallter/a2p2/internal/display"

type Part = display.Part

func EmojiRanges() [][2]rune                { return display.EmojiRanges() }
func JoiningRanges() [][2]rune              { return display.JoiningRanges() }
func RTLLetterRanges() [][2]rune            { return display.RTLLetterRanges() }
func SpacelessRanges() [][2]rune            { return display.SpacelessRanges() }
func HanRanges() [][2]rune                  { return display.HanRanges() }
func HiddenRanges() [][2]rune               { return display.HiddenRanges() }
func Hidden(r rune) bool                    { return display.Hidden(r) }
func EscapeDisplay(s string) string         { return display.EscapeDisplay(s) }
func EscapeDisplayLines(text string) string { return display.EscapeDisplayLines(text) }
func EscapeDisplayText(text string) string  { return display.EscapeDisplayText(text) }
func EscapeChoice(s string) string          { return display.EscapeChoice(s) }
func ChoiceHidden(s string) bool            { return display.ChoiceHidden(s) }
func DisplayHidden(s string) bool           { return display.DisplayHidden(s) }
func Isolate(s string) string               { return display.Isolate(s) }
func Isolated(text string) []Part           { return display.Isolated(text) }
func RightToLeft(s string) bool             { return display.RightToLeft(s) }
func LabelKey(l string) string              { return display.LabelKey(l) }
