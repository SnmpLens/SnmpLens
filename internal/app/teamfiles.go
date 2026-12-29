package app

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
)

// The files a team shares, as this window has them (design/server.md): a copy of them all, in
// folders of this computer beside each other as its own are. Everything reads the copy, whether
// or not the server can be reached. What is changed here is asked of the server first, and the
// copy follows it: at each connection, and when it says that something changed.

// filesOwner is whoever keeps them: the server, or its library itself for a command.
type filesOwner interface {
	// Files are those there are, nil when their last change is still the one numbered have.
	Files(ctx context.Context, have int64) (library.List, error)
	Contents(ctx context.Context, sums []string) ([]library.Content, error)
	Change(ctx context.Context, kind library.Kind, list []library.Change) ([]library.Outcome, error)
	Switch(ctx context.Context, names []string, off bool) error
	Versions(ctx context.Context, name string) ([]library.Version, error)
	Gone(ctx context.Context) ([]library.Version, error)
	Held(ctx context.Context, id int64) (library.Held, error)
}

// teamFiles is the copy.
type teamFiles struct {
	dir   string // where its folders are
	owner filesOwner
	// changed says which kinds of files are no longer the same.
	changed func(kinds []library.Kind)

	ctx     context.Context
	stop    context.CancelFunc
	working sync.WaitGroup

	// settled is closed once the copy has followed its server for the first time, or its
	// server was found not to be there (awaitCopy).
	settled chan struct{}
	once    sync.Once

	// turn is held by whoever writes in the copy.
	turn sync.Mutex

	// mu guards what follows.
	mu  sync.Mutex
	has copied
	// sums are those of the files this process has read or written, by path.
	sums map[string]string
	// looked says that every file was looked at since the start, whatever is known of them,
	// and made how many times something was changed here.
	looked           bool
	made             int
	following, again bool
	state            FilesState
	// retry is the next time it is brought to what the server has, after tries that failed.
	retry *time.Timer
	tries int
}

// copied is what a copy holds: the files that are the team's, and the number of the last change
// it follows, 0 while it is being changed.
type copied struct {
	revision int64
	files    map[fileKey]library.File
}

// fileKey is a file by its name in small letters.
type fileKey struct {
	kind library.Kind
	name string
}

func keyOf(kind library.Kind, name string) fileKey { return fileKey{kind, strings.ToLower(name)} }

func copiedOf(list library.List) copied {
	c := copied{list.Revision, make(map[fileKey]library.File, len(list.Files))}
	for _, f := range list.Files {
		c.files[keyOf(f.Kind, f.Name)] = f
	}
	return c
}

// FilesState is how a copy is doing.
type FilesState struct {
	// Following says that it is being brought to what the server has: Coming files of All
	// have come.
	Following   bool
	Coming, All int
	// Failed is why it is not what the server has.
	Failed error
}

// copyFile says what a copy holds, beside its folders, and comingDir holds what has come and is
// in none of them yet.
const (
	copyFile  = "library.json"
	comingDir = "coming"
	// asideDir is where a file somebody put in the copy by hand goes when the team has
	// another of that name.
	asideDir = "aside"
)

func newTeamFiles(dir string, owner filesOwner, changed func([]library.Kind)) *teamFiles {
	c := &teamFiles{dir: dir, owner: owner, changed: changed, sums: map[string]string{}, settled: make(chan struct{})}
	c.ctx, c.stop = context.WithCancel(context.Background())
	list, err := c.read()
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logs.Warnf("server: what the copy of its files holds is not known, and all of them are looked at again: %v", err)
		}
		list = library.List{}
	}
	c.has = copiedOf(list)
	return c
}

// read is what the copy says it holds.
func (c *teamFiles) read() (list library.List, err error) {
	raw, err := datadir.Read(filepath.Join(c.dir, copyFile))
	if err == nil {
		err = json.Unmarshal(raw, &list)
	}
	return list, err
}

// reread reads it again, for a process that only reads a copy: another one keeps it.
func (c *teamFiles) reread() {
	list, err := c.read()
	if err != nil {
		return // what it held is still there
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.has = copiedOf(list)
}

// none says that nothing of the server's was ever copied here.
func (c *teamFiles) none() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.has.files) == 0
}

// file is one of the team's.
func (c *teamFiles) file(kind library.Kind, name string) (library.File, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.has.files[keyOf(kind, name)]
	return f, ok
}

// modules are those its MIBs declare.
func (c *teamFiles) modules() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]bool{}
	for k, f := range c.has.files {
		if k.kind == library.MIBs && f.Module != "" {
			out[f.Module] = true
		}
	}
	return out
}

// off are the MIBs that are kept and not loaded.
func (c *teamFiles) off() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]bool{}
	for k, f := range c.has.files {
		if k.kind == library.MIBs && f.Off {
			out[f.Name] = true
		}
	}
	return out
}

func (c *teamFiles) stateNow() FilesState {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.state
	s.Following = c.following
	return s
}

func (c *teamFiles) holds() copied {
	c.mu.Lock()
	defer c.mu.Unlock()
	return copied{c.has.revision, maps.Clone(c.has.files)}
}

// write says what it holds from now on. The caller holds turn.
func (c *teamFiles) write(is copied) error {
	list := library.List{Revision: is.revision, Files: slices.SortedFunc(maps.Values(is.files), func(a, b library.File) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})}
	raw, err := json.Marshal(list)
	if err == nil {
		err = os.MkdirAll(c.dir, 0o755)
	}
	if err == nil {
		err = datadir.Write(filepath.Join(c.dir, copyFile), raw)
	}
	if err == nil {
		c.mu.Lock()
		c.has = is
		c.mu.Unlock()
	}
	return err
}

// wake has the copy follow the server, aside and once at a time.
func (c *teamFiles) wake() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return
	}
	if c.following {
		c.again = true
		return
	}
	c.following = true
	c.working.Go(func() {
		for {
			err := c.follow()
			if !errors.Is(err, team.Away) {
				c.settle()
			}
			c.mu.Lock()
			c.became(err)
			if !c.again || c.ctx.Err() != nil {
				c.following = false
				c.mu.Unlock()
				return
			}
			c.again = false
			c.mu.Unlock()
		}
	})
}

// tryAgain and tryAgainAtMost are how long a copy waits after a first failure, twice as long
// after each one that follows, and the longest it does.
const (
	tryAgain       = time.Second
	tryAgainAtMost = time.Minute
)

// became says how following the server ended. What failed here is tried again by itself: on
// Windows a file that something reads is neither deleted nor replaced, be it the MIBs as they
// load or an antivirus, and the copy would be late until the team changes something else. A
// server that is away calls when it is back. The caller holds mu.
func (c *teamFiles) became(err error) {
	if c.retry != nil {
		c.retry.Stop()
	}
	was := c.state.Failed
	c.state.Failed = nil
	if err == nil || errors.Is(err, team.Away) || c.ctx.Err() != nil {
		c.tries = 0
		return
	}
	c.state.Failed = err
	wait := min(tryAgain<<min(c.tries, 10), tryAgainAtMost)
	c.tries++
	c.retry = time.AfterFunc(wait, c.wake)
	if was == nil || was.Error() != err.Error() {
		logs.Warnf("server: the copy of its files is not what it has, and is tried again: %v", err)
	}
}

// settle says that there is nothing more to wait for before the copy is read.
func (c *teamFiles) settle() { c.once.Do(func() { close(c.settled) }) }

// firstFollow is how long the MIBs wait for the copy to follow its server, as a window opens.
const firstFollow = 10 * time.Second

// awaitCopy leaves the server the time to say what it has now, the first time the copy is read.
// Loaded before that, a MIB that is no longer the team's is loaded once more at each start, and
// one that a window does not survive could only be taken out of every computer by hand.
func (a *App) awaitCopy() {
	if a.teamFiles == nil {
		return
	}
	select {
	case <-a.teamFiles.settled:
	case <-a.teamFiles.ctx.Done():
	case <-time.After(firstFollow):
	}
}

// close ends what is being done.
func (c *teamFiles) close() {
	c.mu.Lock()
	c.stop()
	c.mu.Unlock()
	c.working.Wait()
}

// follow has the copy be what the server has.
func (c *teamFiles) follow() error {
	// Something may be changed each time it is asked what there is.
	for range 20 {
		c.mu.Lock()
		made, have := c.made, c.has.revision
		if !c.looked {
			have = 0
		}
		c.mu.Unlock()
		list, err := c.owner.Files(c.ctx, have)
		if err != nil || list.Files == nil {
			return err
		}
		list.Files = slices.DeleteFunc(list.Files, func(f library.File) bool { return !goodFile(f) })
		if err := library.Fits(list.Files); err != nil {
			return err
		}
		is := copiedOf(list)
		if whole, err := c.fetch(is); err != nil {
			return err
		} else if !whole {
			continue
		}
		c.turn.Lock()
		c.mu.Lock()
		same := c.made == made
		c.mu.Unlock()
		if !same {
			// What was changed here meanwhile is not in this list.
			c.turn.Unlock()
			continue
		}
		kinds, err := c.become(is)
		c.turn.Unlock()
		if len(kinds) > 0 {
			c.changed(kinds)
		}
		return err
	}
	return errors.New("the files are changed faster than they come")
}

// goodFile says that a file may be written where its name says: it comes from elsewhere.
func goodFile(f library.File) bool {
	raw, err := hex.DecodeString(f.Sum)
	ok := err == nil && len(raw) == 32 && f.Sum == strings.ToLower(f.Sum) && folderOf[f.Kind] != "" && library.NameOf(f.Kind, f.Name) == nil
	if !ok {
		logs.Warnf("server: a file it has is not taken here: %q", f.Name)
	}
	return ok
}

func (c *teamFiles) folder(kind library.Kind) folder { return folder{c.dir, kind} }

// listing is what the folders hold, by the names their files have on the disk: where a capital
// is its small letter, a file is also found under others.
type listing map[library.Kind]map[string]bool

func (l listing) has(d folder, name string) bool {
	if l[d.kind] == nil {
		l[d.kind] = map[string]bool{}
		entries, _ := os.ReadDir(d.dir())
		for _, e := range entries {
			l[d.kind][e.Name()] = !e.IsDir()
		}
	}
	return l[d.kind][name]
}

// sum is that of a file of the copy, "" for one there is not. A file is read once.
func (c *teamFiles) sum(f library.File, there listing) string {
	d := c.folder(f.Kind)
	if !there.has(d, f.Name) {
		return ""
	}
	path := filepath.Join(d.dir(), f.Name)
	c.mu.Lock()
	is, known := c.sums[path]
	c.mu.Unlock()
	if !known {
		raw, ok, err := d.read(f.Name)
		if err != nil || !ok {
			return ""
		}
		is = library.Sum(raw)
		c.keepSum(path, is)
	}
	return is
}

// keepSum says that of a file now, "" for one that is to be read again.
func (c *teamFiles) keepSum(path, sum string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if sum == "" {
		delete(c.sums, path)
	} else {
		c.sums[path] = sum
	}
}

// coming is where what a file is to hold waits for the others.
func (c *teamFiles) coming(sum string) string { return filepath.Join(c.dir, comingDir, sum) }

func (c *teamFiles) keep(sum string, raw []byte) error {
	if err := os.MkdirAll(filepath.Join(c.dir, comingDir), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.coming(sum), raw, 0o600)
}

func (c *teamFiles) came(sum string) ([]byte, error) {
	raw, err := os.ReadFile(c.coming(sum))
	if err == nil && library.Sum(raw) != sum {
		err = errors.New("it is not whole")
	}
	return raw, err
}

// fetch puts beside the copy all that it is to hold and does not: whole is false when the server
// no longer keeps some of it, having other files by now. What is not what its kind says is left
// out: a file is looked at here as it is at the server's door.
func (c *teamFiles) fetch(is copied) (whole bool, err error) {
	wanted := c.wanted(is)
	defer c.progress(0, 0)
	for all := len(wanted); len(wanted) > 0; {
		c.progress(all-len(wanted), all)
		sums := slices.Sorted(maps.Keys(wanted))
		got, err := c.owner.Contents(c.ctx, sums[:min(len(sums), filesAtOnce)])
		if err != nil || len(got) == 0 {
			return false, err
		}
		for _, one := range got {
			kind, asked := wanted[one.Sum]
			if !asked {
				return false, errors.New("the server sends other files than those it is asked for")
			}
			raw, err := one.Unpack(kind)
			if err != nil {
				return false, err
			}
			if err := library.Check(kind, raw); err != nil {
				maps.DeleteFunc(is.files, func(_ fileKey, f library.File) bool {
					if f.Sum == one.Sum {
						logs.Warnf("server: a file it has is not taken here: %q: %v", f.Name, err)
					}
					return f.Sum == one.Sum
				})
			} else if err := c.keep(one.Sum, raw); err != nil {
				return false, err
			}
			delete(wanted, one.Sum)
		}
	}
	return true, nil
}

// wanted are the contents that this computer has nowhere, with a kind of file that is to hold
// each. What a file of the copy holds is put beside it for the one that takes another name.
func (c *teamFiles) wanted(is copied) map[string]library.Kind {
	c.turn.Lock()
	defer c.turn.Unlock()
	there, held := listing{}, map[string]library.File{}
	for _, f := range c.holds().files {
		if sum := c.sum(f, there); sum != "" {
			held[sum] = f
		}
	}
	out := map[string]library.Kind{}
	for _, f := range is.files {
		if out[f.Sum] != "" || c.sum(f, there) == f.Sum {
			continue
		}
		if _, err := c.came(f.Sum); err == nil {
			continue
		}
		if from, ok := held[f.Sum]; ok {
			if raw, _, err := c.folder(from.Kind).read(from.Name); err == nil && library.Sum(raw) == f.Sum && c.keep(f.Sum, raw) == nil {
				continue
			}
		}
		out[f.Sum] = f.Kind
	}
	return out
}

func (c *teamFiles) progress(coming, all int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Coming, c.state.All = coming, all
}

// become has the copy hold these files, all that it has not being beside it, and says which kinds
// are not as they were. What is in its folders and was never the team's is left alone. The caller
// holds turn.
func (c *teamFiles) become(is copied) ([]library.Kind, error) {
	was, there := c.holds(), listing{}
	changed := map[library.Kind]bool{}
	var gone, come []library.File
	var failed []error
	for k, f := range was.files {
		if now, still := is.files[k]; !still || now.Name != f.Name {
			gone = append(gone, f)
		} else if now.Off != f.Off {
			changed[f.Kind] = true
		}
	}
	for _, f := range is.files {
		if c.sum(f, there) != f.Sum {
			come = append(come, f)
		}
	}
	err := func() error {
		if len(gone)+len(come) > 0 {
			// All of them are its own until this is done: whatever ends it, the next time
			// begins with what there is.
			half := copied{0, maps.Clone(was.files)}
			maps.Copy(half.files, is.files)
			if err := c.write(half); err != nil {
				return err
			}
		}
		// Those that go first: where a capital is its small letter, one of them may be the
		// file that takes its place.
		for _, f := range gone {
			path := filepath.Join(c.folder(f.Kind).dir(), f.Name)
			c.keepSum(path, "")
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed = append(failed, err)
				if k := keyOf(f.Kind, f.Name); is.files[k].Name == "" {
					is.files[k] = f // it is there, and still to go
				}
				continue
			}
			changed[f.Kind] = true
		}
		for _, f := range come {
			raw, err := c.came(f.Sum)
			if _, theirs := was.files[keyOf(f.Kind, f.Name)]; err == nil && !theirs {
				err = c.setAside(f)
			}
			if err == nil {
				err = c.folder(f.Kind).write(f.Name, raw)
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", f.Name, err))
				continue
			}
			c.keepSum(filepath.Join(c.folder(f.Kind).dir(), f.Name), f.Sum)
			changed[f.Kind] = true
		}
		if len(failed) > 0 {
			// One that cannot be written keeps none of the others out, and is tried again.
			is.revision = 0
		}
		return errors.Join(errors.Join(failed...), c.write(is))
	}()
	if err == nil {
		c.mu.Lock()
		c.looked = true
		c.mu.Unlock()
		if err := os.RemoveAll(filepath.Join(c.dir, comingDir)); err != nil {
			logs.Warnf("server: what came of its files cannot be cleared: %v", err)
		}
	}
	return slices.Sorted(maps.Keys(changed)), err
}

// setAside moves what somebody put by hand where a file of the team's comes.
func (c *teamFiles) setAside(f library.File) error {
	path := filepath.Join(c.folder(f.Kind).dir(), f.Name)
	if info, err := os.Lstat(path); err != nil || info.IsDir() {
		return nil // nothing, or what writing the file says
	}
	to := filepath.Join(c.dir, asideDir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), f.Name))
	err := os.MkdirAll(filepath.Dir(to), 0o755)
	if err == nil {
		err = os.Rename(path, to)
	}
	if err == nil {
		logs.Warnf("server: the team has a file named %q: the one that was put there is now %s", f.Name, to)
	}
	return err
}

// unsure has every file looked at again: the copy may not be what is known of it.
func (c *teamFiles) unsure(err error) {
	logs.Warnf("server: a change that was made there is not in the copy yet: %v", err)
	c.mu.Lock()
	c.looked, c.sums = false, map[string]string{}
	c.mu.Unlock()
	c.wake()
}

// --- What is changed here ---

// teamShelf is a folder of the copy.
type teamShelf struct {
	c *teamFiles
	ownShelf
}

// How much is asked of the server at once.
const (
	filesAtOnce = 500
	bytesAtOnce = 8 << 20
)

func (s teamShelf) change(list []*filed) {
	s.c.turn.Lock()
	defer s.c.turn.Unlock()
	var asked []library.Change
	var of []*filed
	files, size := 0, 0
	for _, f := range list {
		is, theirs := s.c.has.files[keyOf(s.kind, f.name)]
		if !theirs && f.body == nil {
			// Put in the copy's folder by hand: it is nobody else's.
			s.ownShelf.change([]*filed{f})
			continue
		}
		if _, _, f.err = s.may(f); f.err != nil {
			continue
		}
		c := library.Change{Name: f.name, Was: is.Sum, To: f.to, Instead: f.instead}
		if f.body != nil {
			c.Body = library.Pack(f.body)
		}
		n := 1 + len(f.instead)
		if files += n; files > filesAtOnce || size+len(c.Body) > bytesAtOnce {
			s.ask(asked, of)
			asked, of, files, size = nil, nil, n, 0
		}
		asked, of, size = append(asked, c), append(of, f), size+len(c.Body)
	}
	s.ask(asked, of)
}

// ask asks the server for some changes, and has the copy follow those it made. The caller holds
// turn.
func (s teamShelf) ask(asked []library.Change, of []*filed) {
	if len(asked) == 0 {
		return
	}
	c := s.c
	out, err := c.owner.Change(c.ctx, s.kind, asked)
	if err == nil && len(out) != len(asked) {
		err = errors.New("the server does not say what became of each file")
	}
	if err != nil {
		for _, f := range of {
			f.err = err
		}
		c.wake() // they may have been made all the same
		return
	}
	is := c.holds()
	for i, f := range of {
		if f.err = out[i].Err(); f.err != nil {
			if errors.Is(f.err, engine.ErrOvertaken) || errors.Is(f.err, engine.ErrGone) || errors.Is(f.err, library.ErrThere) {
				c.wake()
			}
			continue
		}
		if err := s.make(f); err != nil {
			c.unsure(err)
			continue
		}
		s.made(is, f)
	}
	c.changedHere(is)
}

// made has is say what a change that was made made of the copy.
func (s teamShelf) made(is copied, f *filed) {
	path := func(name string) string { return filepath.Join(s.dir(), name) }
	k := keyOf(s.kind, f.name)
	was := is.files[k]
	s.c.keepSum(path(was.Name), "")
	delete(is.files, k)
	switch {
	case f.body != nil:
		for _, name := range f.instead {
			s.c.keepSum(path(name), "")
			delete(is.files, keyOf(s.kind, name))
		}
		was = library.File{Kind: s.kind, Name: f.name, Sum: library.Sum(f.body), Size: int64(len(f.body)), Off: was.Off}
		if s.kind == library.MIBs {
			was.Module = mib.DeclaredModule(path(f.name))
		}
		s.c.keepSum(path(f.name), was.Sum)
		is.files[k] = was
	case f.to != "":
		was.Name = f.to
		is.files[keyOf(s.kind, f.to)] = was
	}
}

// changedHere writes down what a change made of the copy. The number of the last change stays
// the one before it, so that the server is asked what else it has. The caller holds turn.
func (c *teamFiles) changedHere(is copied) {
	if err := c.write(is); err != nil {
		c.unsure(err)
	}
	c.mu.Lock()
	c.made++
	c.mu.Unlock()
}

// turnMibs has MIBs loaded, or kept without being, for everybody.
func (c *teamFiles) turnMibs(names []string, off bool) error {
	if len(names) == 0 {
		return nil
	}
	c.turn.Lock()
	defer c.turn.Unlock()
	if err := c.owner.Switch(c.ctx, names, off); err != nil {
		return err
	}
	is := c.holds()
	for _, name := range names {
		k := keyOf(library.MIBs, name)
		if f, ok := is.files[k]; ok {
			f.Off = off
			is.files[k] = f
		}
	}
	c.changedHere(is)
	return nil
}

// --- What they held ---

func (s teamShelf) copies(name string) ([]MibBackup, error) {
	var list []library.Version
	var err error
	switch {
	case s.kind != library.MIBs:
	case name == "":
		list, err = s.c.owner.Gone(s.c.ctx)
	default:
		list, err = s.c.owner.Versions(s.c.ctx, name)
	}
	out := make([]MibBackup, len(list))
	for i, v := range list {
		out[i] = MibBackup{ID: strconv.FormatInt(v.ID, 10), Name: v.Name, SavedAt: v.At.UTC().Format(time.RFC3339), Size: v.Size, Deleted: v.Gone, By: v.By}
	}
	return out, err
}

func (s teamShelf) copied(id string) (string, []byte, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return "", nil, fmt.Errorf("%q is not a kept copy", id)
	}
	v, err := s.c.owner.Held(s.c.ctx, n)
	if err != nil {
		return "", nil, err
	}
	if err := library.NameOf(s.kind, v.Name); err != nil {
		return "", nil, err
	}
	raw, err := v.Unpack(s.kind)
	return v.Name, raw, err
}
