package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	bundled "github.com/agentic-incubator/sully/skills"
)

// All is the --agent value that means every agent.
const All = "all"

// Marker is a small file Install puts in every skill folder it writes. Uninstall removes only folders
// that have it, so a skill somebody wrote or copied by hand is never taken away.
const Marker = ".installed-by-sully"

const markerText = "This folder was written by `sully skills install`. Running it again replaces the folder.\n"

// prefix is how every folder this package writes or removes begins.
const prefix = "sully-"

// Options says where to put the skills.
type Options struct {
	Agents      []string // agent names, or "all"
	Project     bool     // write into the project's folders instead of the home folder's
	ProjectRoot string   // the project's root; the current folder when empty
	Home        string   // the home folder; the person's own when empty (tests set it)
	DryRun      bool     // report what would happen, write nothing
	FS          fs.FS    // one folder per skill at its root; sully's built-in skills when nil
}

// Result is what happened for one agent.
type Result struct {
	Agent   string   // the agent's name
	Dir     string   // its skills folder
	Skills  []string // the skills written (or removed), sorted
	Skipped string   // why nothing was written (or removed), when that is the case
}

// place is one folder to write into, and the agents that read it.
type place struct {
	dir     string   // as the first of its agents knows it
	real    string   // the same folder with links followed, which is where files go
	agents  []Agent  // the agents that read it
	knownAs []string // the folder as each of those agents knows it; the same as dir unless a link joins two
}

// results reports one outcome for every agent that reads the folder.
func (p place) results(into map[string]Result, names []string, skipped string) {
	for i, a := range p.agents {
		into[a.Name] = Result{Agent: a.Name, Dir: p.knownAs[i], Skills: names, Skipped: skipped}
	}
}

// Install copies the skills into the skills folder of each agent asked for. Agents that share a folder
// get one copy, and each is reported. A skill folder that is already there is replaced in one step:
// the new one is written beside it and swapped in, so an agent never sees half a skill. Everything
// else in the folder is left alone.
func Install(o Options) ([]Result, error) {
	chosen, places, err := o.places()
	if err != nil {
		return nil, err
	}
	fsys := o.FS
	if fsys == nil {
		fsys = bundled.FS()
	}
	names, err := skillNames(fsys)
	if err != nil {
		return nil, err
	}
	done := map[string]Result{}
	for _, p := range places {
		skipped := ""
		if o.DryRun {
			skipped = "dry run: nothing was written"
		} else {
			if err := os.MkdirAll(p.real, 0o755); err != nil { //nolint:gosec // G301: agents must be able to read their skills folder
				return inOrder(chosen, done), fmt.Errorf("could not create the skills folder %s: %w", p.dir, err)
			}
			for _, name := range names {
				if err := installOne(fsys, name, p.real); err != nil {
					return inOrder(chosen, done), fmt.Errorf("could not install %s into %s: %w", name, p.dir, err)
				}
			}
			if err := removeRetired(p.real); err != nil {
				return inOrder(chosen, done), fmt.Errorf("could not take an old skill out of %s: %w", p.dir, err)
			}
		}
		p.results(done, names, skipped)
	}
	return inOrder(chosen, done), nil
}

// Retired are skills an older sully installed that this one no longer ships: sully-file left in 0.2.0,
// when sully stopped moving mail. Install takes such a folder away, but only one sully wrote itself
// (it holds the marker file), so a skill of the person's own with the same name stays.
var Retired = []string{"sully-file"}

// removeRetired takes away the retired skills that sully installed into dir.
func removeRetired(dir string) error {
	ours, err := installed(dir)
	if err != nil {
		return err
	}
	for _, name := range ours {
		if slices.Contains(Retired, name) {
			if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Uninstall removes the skills Install wrote: folders whose names start with "sully-" and that hold
// the marker file. Skill folders without the marker, links, and everything else stay.
func Uninstall(o Options) ([]Result, error) {
	chosen, places, err := o.places()
	if err != nil {
		return nil, err
	}
	done := map[string]Result{}
	for _, p := range places {
		names, err := installed(p.real)
		if err != nil {
			return inOrder(chosen, done), fmt.Errorf("could not look in the skills folder %s: %w", p.dir, err)
		}
		skipped := ""
		switch {
		case len(names) == 0:
			skipped = "no skills installed by sully were found here"
		case o.DryRun:
			skipped = "dry run: nothing was removed"
		default:
			for _, name := range names {
				if err := os.RemoveAll(filepath.Join(p.real, name)); err != nil {
					return inOrder(chosen, done), fmt.Errorf("could not remove %s from %s: %w", name, p.dir, err)
				}
			}
		}
		p.results(done, names, skipped)
	}
	return inOrder(chosen, done), nil
}

// chosen turns the names in Options.Agents into agents, in the order asked for, each once.
func (o Options) chosen() ([]Agent, error) {
	choices := strings.Join(AgentNames(), ", ")
	var out []Agent
	seen := map[string]bool{}
	add := func(a Agent) {
		if !seen[a.Name] {
			seen[a.Name] = true
			out = append(out, a)
		}
	}
	for _, name := range o.Agents {
		name = strings.ToLower(strings.TrimSpace(name))
		switch a, ok := Find(name); {
		case name == "":
		case name == All:
			for _, a := range agents {
				add(a)
			}
		case ok:
			add(a)
		default:
			return nil, fmt.Errorf("sully does not know the agent %q: use one of %s, or %s", name, choices, All)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("say which agent: one of %s, or %s", choices, All)
	}
	return out, nil
}

// places works out the agents asked for and the folders to write into: one per distinct folder.
func (o Options) places() ([]Agent, []place, error) {
	chosen, err := o.chosen()
	if err != nil {
		return nil, nil, err
	}
	base, err := o.base()
	if err != nil {
		return nil, nil, err
	}
	var places []place
	for _, a := range chosen {
		rel := strings.TrimPrefix(a.UserDir, "~/")
		if o.Project {
			rel = a.ProjectDir
		}
		dir := filepath.Join(base, filepath.FromSlash(rel))
		realDir, err := followLinks(dir)
		if err != nil {
			return nil, nil, fmt.Errorf("could not work out where %s points: %w", dir, err)
		}
		found := false
		for i := range places {
			if places[i].real == realDir {
				places[i].agents = append(places[i].agents, a)
				places[i].knownAs = append(places[i].knownAs, dir)
				found = true
				break
			}
		}
		if !found {
			places = append(places, place{dir: dir, real: realDir, agents: []Agent{a}, knownAs: []string{dir}})
		}
	}
	return chosen, places, nil
}

// base is the folder the agents' folders are counted from: the project's root, or the home folder.
func (o Options) base() (string, error) {
	if o.Project {
		if o.ProjectRoot != "" {
			return filepath.Abs(o.ProjectRoot)
		}
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("could not tell which folder this is: %w", err)
		}
		return cwd, nil
	}
	if o.Home != "" {
		return filepath.Abs(o.Home)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not find your home folder: %w", err)
	}
	return home, nil
}

// followLinks returns dir with links followed, as far as dir exists. A skills folder that is itself a
// link (to a dotfiles folder, or to another agent's skills folder) is the person's own arrangement, so
// it is followed, and two agents whose folders turn out to be the same folder get one copy.
func followLinks(dir string) (string, error) {
	rest := ""
	for p := dir; ; {
		realPath, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(realPath, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return dir, nil
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// inOrder returns the results that exist so far, in the order the agents were asked for.
func inOrder(chosen []Agent, done map[string]Result) []Result {
	out := make([]Result, 0, len(done))
	for _, a := range chosen {
		if r, ok := done[a.Name]; ok {
			out = append(out, r)
		}
	}
	return out
}

var skillName = regexp.MustCompile(`^sully-[a-z0-9]+(-[a-z0-9]+)*$`)

// skillNames lists the skills in fsys: the folders at its root that hold a SKILL.md.
func skillNames(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("could not read the skills that come with sully: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := fs.Stat(fsys, path.Join(e.Name(), "SKILL.md")); err != nil {
			continue
		}
		if !skillName.MatchString(e.Name()) {
			return nil, fmt.Errorf("the skill folder %q has a name sully will not install: every skill is named sully-something, in lowercase", e.Name())
		}
		names = append(names, e.Name())
	}
	if len(names) == 0 {
		return nil, errors.New("there are no skills to install")
	}
	sort.Strings(names)
	return names, nil
}

// installOne writes one skill into dir, replacing a folder of the same name. The new folder is written
// under a hidden name first; the old one is moved aside, the new one takes its name, and only then is
// the old one removed. If the swap fails, the old folder is put back.
func installOne(fsys fs.FS, name, dir string) (err error) {
	tmp, err := os.MkdirTemp(dir, "."+name+".new-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err = copyTree(fsys, name, tmp); err != nil {
		return err
	}
	if err = writeFile(filepath.Join(tmp, Marker), []byte(markerText), 0o644); err != nil {
		return err
	}
	if err = os.Chmod(tmp, 0o755); err != nil { //nolint:gosec // G302: agents must be able to read the skill
		return err
	}

	dest := filepath.Join(dir, name)
	old := ""
	// Lstat, not Stat: if the name is a link, the link itself is moved aside and removed. What it points
	// at is never opened, written or removed.
	if _, statErr := os.Lstat(dest); statErr == nil {
		old = filepath.Join(dir, "."+name+".old-"+strings.TrimPrefix(filepath.Base(tmp), "."+name+".new-"))
		if err = os.Rename(dest, old); err != nil {
			return err
		}
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}
	if err = os.Rename(tmp, dest); err != nil {
		if old != "" {
			_ = os.Rename(old, dest)
		}
		return err
	}
	if old != "" {
		// The new skill is in place. A leftover old copy under its hidden name is untidy, not broken.
		if rmErr := os.RemoveAll(old); rmErr != nil {
			return fmt.Errorf("the new skill is in place, but the old copy could not be removed (%s): %w", old, rmErr)
		}
	}
	return nil
}

// copyTree writes the files of one skill folder from fsys into dest, which is a new, empty folder.
func copyTree(fsys fs.FS, name, dest string) error {
	return fs.WalkDir(fsys, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, name), "/")
		if rel == "" {
			return nil
		}
		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			return fmt.Errorf("%s would be written outside the skill folder", p)
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		switch {
		case d.IsDir():
			if err := os.Mkdir(target, 0o755); err != nil { //nolint:gosec // G301: agents must be able to read the skill
				return err
			}
			return os.Chmod(target, 0o755) //nolint:gosec // G302: the same, whatever the umask
		case d.Type().IsRegular():
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			return writeFile(target, data, modeFor(rel))
		default:
			return fmt.Errorf("%s is not a plain file or folder, so it was not copied", p)
		}
	})
}

// modeFor says which files may run: those in a skill's scripts folder and shell scripts. The files
// built into sully carry no mode of their own, so it is decided here.
func modeFor(rel string) fs.FileMode {
	if strings.HasPrefix(rel, "scripts/") || strings.HasSuffix(rel, ".sh") {
		return 0o755
	}
	return 0o644
}

// writeFile writes a new file with exactly this mode, whatever the umask says.
func writeFile(name string, data []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(name, mode)
}

// installed lists the skill folders in dir that Install wrote: real folders (not links) named
// sully-something that hold the marker file. A folder that does not exist has none.
func installed(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !e.IsDir() {
			continue // e.IsDir is false for a link, even a link to a folder
		}
		info, err := os.Lstat(filepath.Join(dir, e.Name(), Marker))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}
