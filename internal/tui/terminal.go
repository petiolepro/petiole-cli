package tui

import (
	"os"
	"strings"
	"sync"

	"golang.org/x/term"
)

// Key is a key pressed.
type Key rune

const (
	KeyEnter     Key = '\r'
	KeyInterrupt Key = 0x03
	KeyEscape    Key = 0x1b
)

// Screen is a terminal the view takes over.
type Screen interface {
	// Start takes the terminal: a screen of the view's own, the cursor
	// hidden, and each key as it is pressed.
	Start() error
	// Stop gives the terminal back as it was.
	Stop()
	// Size is the terminal's width and height.
	Size() (int, int)
	// Draw shows a frame: lines from the top, each narrower than the
	// terminal.
	Draw(lines []string)
	// Keys are the keys pressed.
	Keys() <-chan Key
}

// Terminal is the Screen of the terminal at in and out.
type Terminal struct {
	in, out *os.File
	state   *term.State
	restore func()
	keys    chan Key
	once    sync.Once
	last    string
	// taken says the terminal is the view's, until Stop.
	taken bool
}

// NewTerminal is the terminal of in and out, which must both be one.
func NewTerminal(in, out *os.File) *Terminal {
	return &Terminal{in: in, out: out, keys: make(chan Key, 16)}
}

func (t *Terminal) Start() error {
	restore, err := enableVT(t.out)
	if err != nil {
		return err
	}
	state, err := term.MakeRaw(int(t.in.Fd()))
	if err != nil {
		restore()
		return err
	}
	t.state, t.restore, t.taken = state, restore, true
	t.last = ""
	// The terminal's other screen, the cursor hidden, cleared.
	t.out.WriteString("\x1b[?1049h\x1b[?25l\x1b[H\x1b[2J")
	t.once.Do(func() { go t.read() })

	return nil
}

// Stop gives the terminal back; a second Stop does nothing.
func (t *Terminal) Stop() {
	if !t.taken {
		return
	}
	t.taken = false
	t.out.WriteString("\x1b[0m\x1b[?25h\x1b[?1049l")
	if t.state != nil {
		term.Restore(int(t.in.Fd()), t.state)
		t.state = nil
	}
	if t.restore != nil {
		t.restore()
		t.restore = nil
	}
}

func (t *Terminal) Size() (int, int) {
	width, height, err := term.GetSize(int(t.out.Fd()))
	if err != nil || width <= 0 || height <= 0 {
		return 80, 24
	}

	return width, height
}

// Draw writes a frame over the last, line by line, and clears what is
// left of each line and below the last. A frame like the last is not
// written again.
func (t *Terminal) Draw(lines []string) {
	var b strings.Builder
	b.WriteString("\x1b[H")
	for i, line := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(line)
		b.WriteString("\x1b[0m\x1b[K")
	}
	b.WriteString("\x1b[J")
	frame := b.String()
	if frame == t.last {
		return
	}
	t.last = frame
	t.out.WriteString(frame)
}

func (t *Terminal) Keys() <-chan Key {
	return t.keys
}

// read passes on the keys pressed. A sequence a key such as an arrow
// sends, which begins with Escape and "[", is passed on as nothing.
func (t *Terminal) read() {
	buffer := make([]byte, 64)
	for {
		n, err := t.in.Read(buffer)
		if err != nil {
			close(t.keys)
			return
		}
		input := buffer[:n]
		if n > 1 && input[0] == 0x1b && (input[1] == '[' || input[1] == 'O') {
			continue
		}
		for _, r := range string(input) {
			if r == '\n' {
				r = '\r'
			}
			t.keys <- Key(r)
		}
	}
}
