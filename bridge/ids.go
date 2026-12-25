package main

import "strings"

// UserID is the account ID (ACI) of somebody who uses this bridge.
type UserID string

// ChatID names a chat: "g:" and the ID of a group, or "u:" and the account ID of a person. Somebody whose
// account ID is not known goes by their phone number.
type ChatID string

func groupChat(group string) ChatID   { return ChatID("g:" + group) }
func personChat(person string) ChatID { return ChatID("u:" + person) }

func (c ChatID) group() (string, bool)  { return strings.CutPrefix(string(c), "g:") }
func (c ChatID) person() (string, bool) { return strings.CutPrefix(string(c), "u:") }

// userError is a problem the web page can explain, by its code.
type userError string

func (e userError) Error() string { return string(e) }
