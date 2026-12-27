package workflow

import (
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func gitAt(dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if !one(key, "GIT_INDEX_FILE", "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	b, err := cmd.Output()
	require(err == nil, "git "+args[0]+" failed")
	return strings.TrimSpace(string(b))
}
func git(args ...string) string { return gitAt("", args...) }
func (c *client) origin() {
	url := git("remote", "get-url", "--all", "origin")
	require(!strings.Contains(url, "\n") && url == git("remote", "get-url", "--push", "--all", "origin"), "ambiguous origin")
	dest := strings.TrimSuffix(strings.TrimRight(strings.ToLower(url), "/"), ".git")
	repo := strings.ToLower(c.repo)
	require(one(dest, "https://github.com/"+repo, "git@github.com:"+repo, "ssh://git@github.com/"+repo) || filepath.IsAbs(url) && strings.HasSuffix(filepath.ToSlash(dest), "/"+repo), "origin does not match repository")
}
func observation(n int, b []byte) object {
	v := obj(decode(b))
	require(num(v["issue"]) == n, "wrong receipt issue")
	g := num(v["gate"])
	require(g >= 1 && g <= 4, "invalid gate")
	hash := sha1.New()
	fmt.Fprintf(hash, "blob %d%c", len(b), 0)
	hash.Write(b)
	o := object{"sha256": fmt.Sprintf("%x", sha256.Sum256(b)), "blob": fmt.Sprintf("%x", hash.Sum(nil))}
	keys := []string{"head", "base", "result", "time", "environment", "execution", "harness"}
	if v["result"] == "skipped" {
		keys = append(keys, "policy", "reason")
	}
	for _, k := range keys {
		require(text(v[k]), "missing "+k)
		o[k] = v[k]
	}
	require(!stamp(o["time"]).IsZero() && sha(str(o["head"])) && sha(str(o["base"])) && one(str(o["result"]), "pending", "running", "passed", "failed", "blocked", "skipped", "stale"), "invalid receipt")
	return o
}
func (c *client) publish(n int, args []string) []object {
	require(!c.offline, "missing receipt files")
	prFlag, attachments, files := parseReceiptsArgs(args)
	if c.policy().Repository.Evidence.Store == "artifact" {
		return c.publishArtifacts(n, prFlag, attachments, files)
	}
	require(prFlag == 0 && len(attachments) == 0, "artifact flags require repository.evidence.store=artifact")
	return c.publishBranch(n, files)
}
func (c *client) publishBranch(n int, files []string) []object {
	require(!c.offline && len(files) > 0, "missing receipt files")
	observations := []object{}
	batch := map[string][]byte{}
	blobs := map[string]string{}
	paths := []string{}
	for _, file := range files {
		b := must(os.ReadFile(file))
		o := observation(n, b)
		observations = append(observations, o)
		path := fmt.Sprintf("docs/exec/%d/%s.json", n, o["sha256"])
		if batch[path] == nil {
			paths = append(paths, path)
		}
		batch[path] = b
		blobs[path] = str(o["blob"])
	}
	c.origin()
	ref := "refs/heads/evidence/" + strconv.Itoa(n)
	refs := strings.Fields(git("ls-remote", "origin", ref, "HEAD"))
	parent := ""
	exists := false
	for j := 0; j+1 < len(refs); j += 2 {
		if refs[j+1] == ref {
			parent = refs[j]
			exists = true
			break
		}
		if refs[j+1] == "HEAD" {
			parent = refs[j]
		}
	}
	require(sha(parent), "missing evidence base")
	git("fetch", "--no-tags", "--no-write-fetch-head", "origin", parent)
	stored := func(commit string) map[string]bool {
		found := map[string]bool{}
		args := append([]string{"ls-tree", "-r", "--full-tree", commit, "--"}, paths...)
		for line := range strings.SplitSeq(git(args...), "\n") {
			if line == "" {
				continue
			}
			meta, name, _ := strings.Cut(line, "\t")
			require(meta == "100644 blob "+blobs[name], "receipt conflict")
			found[name] = true
		}
		return found
	}
	found := stored(parent)
	if exists && len(found) == len(paths) {
		return observations
	}
	tmp := must(os.MkdirTemp("", "devloop-"))
	defer os.RemoveAll(tmp)
	tree := filepath.Join(tmp, "tree")
	git("worktree", "add", "--detach", tree, parent)
	defer git("worktree", "remove", "--force", tree)
	root := must(os.OpenRoot(tree))
	defer root.Close()
	for _, name := range paths {
		if found[name] {
			continue
		}
		for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
			if info, err := root.Lstat(dir); err == nil {
				require(info.IsDir(), "unsafe receipt path")
			}
		}
		require(root.MkdirAll(filepath.Dir(name), 0755) == nil, "invalid receipt path")
		f := must(root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644))
		_, err := f.Write(batch[name])
		require(f.Close() == nil && err == nil, "receipt write failed")
		blob := gitAt(tree, "hash-object", "-w", "--no-filters", name)
		require(blob == blobs[name], "changed receipt")
		gitAt(tree, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+name)
	}
	if len(found) != len(paths) {
		gitAt(tree, "commit", "-m", fmt.Sprintf("docs: record gate evidence for issue %d", n))
		tip := gitAt(tree, "rev-parse", "HEAD")
		require(len(stored(tip)) == len(paths), "missing receipt")
		for name := range strings.SplitSeq(gitAt(tree, "diff", "--name-only", parent, tip), "\n") {
			require(slices.Contains(paths, name), "unexpected evidence change")
		}
	}
	gitAt(tree, "push", "origin", "HEAD:"+ref)
	return observations
}
