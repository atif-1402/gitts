package tui

import tea "charm.land/bubbletea/v2"

// LoadSync runs Init/load commands synchronously for deterministic tests/demo dump.
func LoadSync(m Model) Model {
	cmd := m.Init()
	msgs := runCmds(cmd)
	for len(msgs) > 0 {
		msg := msgs[0]
		msgs = msgs[1:]
		mm, cmd2 := m.Update(msg)
		m = mm.(Model)
		msgs = append(msgs, runCmds(cmd2)...)
	}
	return m
}

func runCmds(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, runCmds(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}
