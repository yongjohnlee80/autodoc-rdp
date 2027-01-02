//go:build linux

package card

import (
	"fmt"
	"slices"
	"time"

	tuidecl "github.com/yongjohnlee80/golib/tui/decl"

	"github.com/yongjohnlee80/autodoc-rdp/internal/store"
)

// THE LIST OF CONNECTIONS, and the form for one of them.

// reload reads the connections again, and shows them: the file is the user's to edit too.
func (c *Card) reload() {
	conns, err := c.store.Connections()
	if err != nil {
		c.say(err.Error())
		return
	}
	c.conns = conns
	c.refresh()
}

// refresh shows the list as it is now.
func (c *Card) refresh() {
	c.chosen = min(max(c.chosen, 0), max(len(c.conns)-1, 0))
	rows := make([]tuidecl.Row, len(c.conns))
	for i, x := range c.conns {
		mark := "  "
		if c.try != nil && c.try.up() && c.try.conn == x {
			mark = "● "
		}
		rows[i] = tuidecl.Row{"label": mark + x.Name}
	}
	c.rows.Reset(rows)
	c.set(map[string]any{"App.some": len(rows) > 0, "App.chosen": c.chosen, "App.details": c.details()})
	c.title()
}

func (c *Card) choose(i int) {
	if i >= 0 && i < len(c.conns) && i != c.chosen {
		c.chosen = i
		c.set(map[string]any{"App.chosen": i, "App.details": c.details()})
	}
}

// details are the chosen connection's.
func (c *Card) details() string {
	if len(c.conns) == 0 {
		return "No connections yet."
	}
	x := c.conns[c.chosen]
	password := "asked for each time"
	if x.Command != "" {
		password = "from “" + x.Command + "”"
	}
	known, last := "not seen yet", "never"
	if m, ok, err := c.store.Known(x.Address); err != nil {
		known = err.Error()
	} else if ok {
		known = "known since " + day(m.Since)
		if !m.Last.IsZero() {
			last = m.Last.Local().Format("2 January 2006, 15:04")
		}
	}
	return fmt.Sprintf("Address         %s\nUser            %s\nPassword        %s\nCertificate     %s\nLast connected  %s", x.Address, x.User, password, known, last)
}

func day(t time.Time) string { return t.Local().Format("2 January 2006") }

func (c *Card) create() { c.fill("New connection", -1, store.Connection{}, "") }

func (c *Card) edit() {
	if len(c.conns) > 0 {
		x := c.conns[c.chosen]
		c.fill("Edit "+x.Name, c.chosen, x, "")
	}
}

// fill opens the form with x in its fields.
func (c *Card) fill(title string, i int, x store.Connection, refused string) {
	c.say("")
	c.editing = i
	for _, v := range []store.Connection{{Name: " ", Address: " ", User: " ", Command: " "}, x} { // a field takes its text again only when that changes
		c.set(map[string]any{"App.formName": v.Name, "App.formAddress": v.Address, "App.formUser": v.User, "App.formCommand": v.Command})
	}
	c.set(map[string]any{"App.formTitle": title, "App.formError": refused})
	c.open("form")
}

// save is the form's answer: its name, address, user and command. One that can't be saved opens it again, and says
// why.
func (c *Card) save(text ...string) {
	c.shut()
	x := store.Connection{Name: text[0], Address: text[1], User: text[2], Command: text[3]}
	conns, err := c.store.Connections() // as the file is now
	if err == nil {
		c.conns = conns
		err = x.Valid()
	}
	i := c.editing
	if err == nil && i >= len(conns) {
		err = fmt.Errorf("The list was changed elsewhere. Look again at what you edit.")
	}
	if err == nil && slices.ContainsFunc(conns, func(o store.Connection) bool { return o.Name == x.Name && (i < 0 || o != conns[i]) }) {
		err = fmt.Errorf("There is a connection called %s already.", x.Name)
	}
	if err == nil {
		if i < 0 {
			conns, i = append(conns, x), len(conns)
		} else {
			conns[i] = x
		}
		err = c.store.SetConnections(conns)
	}
	if err != nil {
		c.refresh() // the list may be shorter than it was
		title := "New connection"
		if c.editing >= 0 {
			title = "Edit " + x.Name
		}
		c.fill(title, c.editing, x, err.Error())
		return
	}
	c.conns, c.chosen = conns, i
	c.refresh()
}

func (c *Card) askRemove() {
	if len(c.conns) == 0 {
		return
	}
	c.say("")
	x := c.conns[c.chosen]
	c.ask("Remove "+x.Name+"?", "Its address, its user and its known certificate are forgotten. Nothing changes on the machine.",
		"&No, keep it", "&Yes, remove it", func(yes bool) {
			if yes {
				c.remove(x)
			}
		})
}

func (c *Card) remove(x store.Connection) {
	conns, err := c.store.Connections()
	if err == nil {
		conns = slices.DeleteFunc(conns, func(o store.Connection) bool { return o == x })
		err = c.store.SetConnections(conns)
	}
	// another connection to the same machine still knows it
	if err == nil && !slices.ContainsFunc(conns, func(o store.Connection) bool { return o.Address == x.Address }) {
		err = c.store.Forget(x.Address)
	}
	if err != nil {
		c.say(err.Error())
		return
	}
	if c.try != nil && c.try.conn == x {
		c.end()
	}
	c.conns = conns
	c.refresh()
}
