//go:build linux

// Package card is the remote desktop as an AutoDoc card: a form of connections, and the picture of the one that is
// open.
//
// Everything a Card keeps is its loop's, which is the form's program's (plugin/decl): what AutoDoc tells, what the
// session tells and what the user answers are each posted there. What takes long runs elsewhere, for one attempt,
// and its answer counts only while that attempt is still the one there is.
package card

import (
	"context"
	_ "embed"
	"fmt"
	"sync"
	"time"

	"github.com/yongjohnlee80/autodoc/plugin"
	"github.com/yongjohnlee80/autodoc/plugin/decl"
	gdecl "github.com/yongjohnlee80/golib/decl"
	"github.com/yongjohnlee80/golib/parse/qml"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
	"github.com/yongjohnlee80/golib/tui/decl/controls"

	"github.com/yongjohnlee80/autodoc-rdp/internal/screen"
	"github.com/yongjohnlee80/autodoc-rdp/internal/sound"
	"github.com/yongjohnlee80/autodoc-rdp/internal/store"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

//go:embed card.qml
var layout []byte

// Host is AutoDoc, as the card speaks to it besides its form: *plugin.Peer.
type Host interface {
	Title(title string) error
	Close() error
	Notify(n plugin.Notice) error
	SurfaceShown(shown bool) error
	SetPointerShape(shape string) error
	WriteClipboard(text string) error
}

// Card is the plugin.
type Card struct {
	*decl.Card
	engine remote.Engine
	store  *store.Store
	screen *screen.Screen
	now    func() time.Time
	plays  func(failed func(error)) player // makes one that plays a session's sound

	ctx    context.Context // ends with the plugin
	cancel context.CancelFunc
	draws  sync.Once
	quiets sync.WaitGroup // players that are ending

	opened struct { // the sessions that were opened and not closed yet
		sync.Mutex
		all map[remote.Session]bool
	}

	// the loop's
	host    Host
	prog    *tuidecl.Program
	conns   []store.Connection
	rows    *tuidecl.ListModel // conns, as the list shows them
	chosen  int
	editing int            // the connection that the form edits; -1 for a new one
	dialog  string         // the one that is open, by its id
	dialogs int            // how many were opened: one that is opened again is another
	answer  func(yes bool) // to the question that is open
	desk    bool           // the card shows the picture, and not the form
	try     *attempt       // the one connection there is, from its choice to its end; nil for none
	focused bool
	hidden  bool
	menu    bool
	entries []screen.Item          // the menu's, while it is open
	held    map[remote.Button]bool // the buttons that were pressed on the picture
	wheel   float32                // what was turned and is less than a step
	told    bool                   // the user was told how to come back from a desktop
	sizing  *time.Timer
}

// New is the card, with engine for its connections and st for what it keeps.
func New(engine remote.Engine, st *store.Store) *Card {
	c := &Card{engine: engine, store: st, now: time.Now, plays: func(failed func(error)) player { return sound.New(failed) }, rows: tuidecl.NewListModel("label"), held: map[remote.Button]bool{}, editing: -1}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.opened.all = map[remote.Session]bool{}
	c.screen = screen.New(func() { c.Post(c.pictureReady) })
	c.Card = decl.New(decl.Options{Program: c.options(), Setup: func(p *tuidecl.Program, peer *plugin.Peer) error {
		c.prog = p
		if c.host == nil { // a test brings its own
			c.host = peer
		}
		c.reload()
		return c.host.SurfaceShown(false)
	}})
	return c
}

// options are the form's: its layout, what it shows and what it can ask of the card.
func (c *Card) options() []tuidecl.ProgramOption {
	return []tuidecl.ProgramOption{
		tuidecl.LayoutSource("card.qml", layout),
		tuidecl.Singleton("rdp", "1.0", "App"),
		tuidecl.Types(controls.Types()...),
		tuidecl.Sources(map[string]any{
			"App.problem": "", "App.hasProblem": false, "App.connections": c.rows, "App.chosen": 0, "App.details": "", "App.some": false,
			"App.formTitle": "", "App.formError": "", "App.formName": "", "App.formAddress": "", "App.formUser": "", "App.formCommand": "",
			"App.askTitle": "", "App.askText": "", "App.askNo": "", "App.askYes": "",
			"App.passwordTitle": "", "App.passwordError": "", "App.passwordFor": "", "App.busyTitle": "", "App.busyText": "",
		}),
		tuidecl.Handlers(map[string]gdecl.HandlerFunc{
			"App.connect": c.on0(c.connectChosen), "App.create": c.on0(c.create), "App.edit": c.on0(c.edit), "App.remove": c.on0(c.askRemove),
			"App.hide": c.on0(func() { _ = c.host.Close() }), "App.cancel": c.onCancel,
			"App.yes": c.in("question", func(...string) { c.answered(true) }), "App.no": c.in("question", func(...string) { c.answered(false) }),
			"App.choose": c.onInt(c.choose),
			"App.save":   c.in("form", c.save), "App.saveByEnter": c.in("form", c.save), "App.leaveForm": c.in("form", func(...string) { c.shut() }),
			"App.signIn": c.in("password", c.password), "App.signInByEnter": c.in("password", c.password),
		}),
	}
}

// on0, onInt, in and onCancel are handlers of the form's. Each is carried out once the widget that asked is done: a
// dialog that was answered is still closing as it says so.
func (c *Card) on0(do func()) gdecl.HandlerFunc {
	return func([]qml.SpecValue) error { c.Post(do); return nil }
}

func (c *Card) onInt(do func(int)) gdecl.HandlerFunc {
	return func(args []qml.SpecValue) error {
		i, err := tuidecl.Arg(args, 0)
		if err != nil {
			return err
		}
		var n int
		if _, err := fmt.Sscan(i, &n); err != nil {
			return err
		}
		c.Post(func() { do(n) })
		return nil
	}
}

// in is the handler of an answer in the dialog id. The answer is that dialog's as it is open now: it is taken once,
// though Enter in a field and the button may both give it, and never for a dialog that is opened meanwhile.
func (c *Card) in(id string, do func(text ...string)) gdecl.HandlerFunc {
	return func(args []qml.SpecValue) error {
		text := make([]string, len(args))
		for i := range args {
			var err error
			if text[i], err = tuidecl.Arg(args, i); err != nil {
				return err
			}
		}
		n := c.dialogs
		c.Post(func() {
			if c.dialog == id && c.dialogs == n {
				do(text...)
			}
		})
		return nil
	}
}

// onCancel ends the attempt there is as the user says so, whatever it has come to by its turn, and no later one.
func (c *Card) onCancel([]qml.SpecValue) error {
	a := c.try
	c.Post(func() {
		if a != nil && c.try == a {
			c.end()
			c.showForm()
		}
	})
	return nil
}

// Close implements plugin.Handler: the connection ends with the card, and what runs over there goes on.
func (c *Card) Close() {
	c.cancel()
	c.Card.Close() // the loop is over from here on
	if c.try != nil && c.try.hands != nil {
		c.try.hands.Leave() // waits for the key that is being sent, so that none follows the release
		c.try.hands.Stop()
	}
	if c.try != nil && c.try.player != nil {
		c.hush(c.try.player)
	}
	defer c.quiets.Wait()
	c.opened.Lock()
	all := c.opened.all
	c.opened.all = nil
	c.opened.Unlock()
	var wg sync.WaitGroup
	for s := range all {
		wg.Go(func() {
			_ = s.Release() // what runs over there goes on, and would have a key held down
			_ = s.Close()
		})
	}
	wg.Wait()
}

// keep notes a session that was opened; false once the card has closed, and then s is closed.
func (c *Card) keep(s remote.Session) bool {
	c.opened.Lock()
	defer c.opened.Unlock()
	if c.opened.all == nil {
		go s.Close()
		return false
	}
	c.opened.all[s] = true
	return true
}

// drop closes s, off the loop: on a dead line that may take a moment.
func (c *Card) drop(s remote.Session) {
	go func() {
		_ = s.Release()
		_ = s.Close()
		c.opened.Lock()
		delete(c.opened.all, s)
		c.opened.Unlock()
	}()
}

func (c *Card) set(values map[string]any) {
	if err := c.prog.SetMany(values); err != nil {
		logf("the form: %v", err)
	}
}

// open shows the dialog id, in place of any other.
func (c *Card) open(id string) {
	c.shut()
	if err := c.prog.Call(id, "open"); err != nil {
		logf("the dialog %s: %v", id, err)
		return
	}
	c.dialog = id
	c.dialogs++
}

// shut closes the dialog that is open, and forgets what was typed and asked there.
func (c *Card) shut() {
	if c.dialog == "password" {
		_ = c.prog.Call("secret", "clear")
	}
	if c.dialog != "" {
		_ = c.prog.Call(c.dialog, "close")
	}
	c.dialog, c.answer = "", nil
}

// ask asks a question, whose first answer, and Enter's, is no.
func (c *Card) ask(title, text, no, yes string, answer func(yes bool)) {
	c.set(map[string]any{"App.askTitle": title, "App.askText": text, "App.askNo": no, "App.askYes": yes})
	c.open("question")
	c.answer = answer
}

func (c *Card) answered(yes bool) {
	answer := c.answer
	c.shut()
	if answer != nil {
		answer(yes)
	}
}

// say says what went wrong above the list, or nothing any more.
func (c *Card) say(problem string) {
	c.set(map[string]any{"App.problem": problem, "App.hasProblem": problem != ""})
}

func (c *Card) tell(format string, a ...any) {
	_ = c.host.Notify(plugin.Notice{Message: fmt.Sprintf(format, a...)})
}

// title says on the card's frame which machine it is about.
func (c *Card) title() {
	t := "Remote desktop"
	if c.try != nil {
		t += " · " + c.try.conn.Name
	}
	_ = c.host.Title(t)
}
