package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

const kubeconfigOperation = "GetKubernetesClusterKubeconfig"

// updateKubeconfigCommand builds `hikube kubernetes update-kubeconfig`, the
// counterpart of `aws eks update-kubeconfig`.
func (a *App) updateKubeconfigCommand(svc *apimodel.Service) *cobra.Command {
	get := svc.OperationByAPIName(kubeconfigOperation)
	if get == nil || svc.Operation("update-kubeconfig") != nil {
		return nil
	}
	var (
		name        string
		path        string
		alias       string
		dryRun      bool
		keepContext bool
	)
	cmd := &cobra.Command{
		Use:   "update-kubeconfig",
		Short: "Add or update a cluster in your kubeconfig file",
		Long: `Configure kubectl to connect to a managed Kubernetes cluster.

The command downloads the kubeconfig of the cluster and merges it into your
kubeconfig file, creating the file if needed. The other clusters, users and
contexts of the file are left untouched.

The file is the one given with --kubeconfig, else the first file listed in
the KUBECONFIG environment variable, else ~/.kube/config.

The cluster and user entries are named hikube_<project-id>_<cluster-name>,
which cannot collide with entries of other providers or projects. The context
is named hikube-<cluster-name> unless --alias is given, and becomes the
current context unless --keep-current-context is given.

The kubeconfig returned by Hikube grants full administrator access to the
cluster: reading it requires an API key with the admin scope.

A kubeconfig can do more than hold credentials: it can tell kubectl to run a
command or to read files on your machine. From the kubeconfig returned by the
API, the user entry is therefore only accepted with credentials carried by the
file itself (client-certificate-data, client-key-data, token). Anything else,
such as exec, auth-provider or tokenFile, is refused and nothing is written.`,
		Example: `  hikube kubernetes update-kubeconfig --name prod
  hikube kubernetes update-kubeconfig --name prod --alias prod --keep-current-context
  hikube kubernetes update-kubeconfig --name prod --dry-run > prod.kubeconfig`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "help" {
				return cmd.Help()
			}
			if len(args) > 0 {
				return usagef("Unknown options: %s", joinArgs(args))
			}
			if name == "" {
				return usagef("the following arguments are required: --name")
			}
			s, err := a.newSession()
			if err != nil {
				return err
			}
			project, err := s.project()
			if err != nil {
				return err
			}
			input := ojson.NewMap()
			input.Set("name", name)
			resp, err := s.call(cmd.Context(), get, input)
			if err != nil {
				return err
			}
			raw, _ := lookupPath(resp, []string{"kubeconfig"})
			content, _ := raw.(string)
			if content == "" {
				return failf("the API returned no kubeconfig for cluster %q", name)
			}

			names := kubeNames{
				entry:   fmt.Sprintf("hikube_%s_%s", project, name),
				context: "hikube-" + name,
			}
			if alias != "" {
				names.context = alias
			}
			if dryRun {
				merged, _, err := mergeKubeconfig(nil, []byte(content), names, true)
				if err != nil {
					return failf("%v", err)
				}
				_, err = a.opts.Stdout.Write(merged)
				return err
			}

			target := a.kubeconfigPath(path)
			existing, err := os.ReadFile(target)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return failf("read %s: %v", target, err)
			}
			merged, added, err := mergeKubeconfig(existing, []byte(content), names, !keepContext)
			if err != nil {
				var fromAPI *serverKubeconfigError
				if errors.As(err, &fromAPI) {
					return failf("%v", err)
				}
				return failf("%s: %v", target, err)
			}
			if err := writeFileAtomic(target, merged, 0o600); err != nil {
				return failf("write %s: %v", target, err)
			}
			if added {
				fmt.Fprintf(a.opts.Stdout, "Added new context %s to %s\n", names.context, target)
			} else {
				fmt.Fprintf(a.opts.Stdout, "Updated context %s in %s\n", names.context, target)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.SortFlags = false
	f.StringVar(&name, "name", "", "The name of the cluster.")
	f.StringVar(&path, "kubeconfig", "", "The kubeconfig file to update. Defaults to the first file of the KUBECONFIG environment variable, or ~/.kube/config.")
	f.StringVar(&alias, "alias", "", "The name of the context. Defaults to hikube-<cluster-name>.")
	f.BoolVar(&dryRun, "dry-run", false, "Print the kubeconfig that would be merged instead of writing it.")
	f.BoolVar(&keepContext, "keep-current-context", false, "Do not switch the current context to the cluster.")
	return cmd
}

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += ", "
		}
		out += a
	}
	return out
}

func (a *App) kubeconfigPath(flag string) string {
	if flag != "" {
		return flag
	}
	if env, ok := a.opts.LookupEnv("KUBECONFIG"); ok {
		for _, p := range filepath.SplitList(env) {
			if p != "" {
				return p
			}
		}
	}
	home := a.opts.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".kube", "config")
}

// kubeNames are the names given to the merged entries.
type kubeNames struct {
	entry   string // cluster and user entries
	context string
}

// serverKubeconfigError is a problem with the kubeconfig returned by the API,
// as opposed to one with the file being updated.
type serverKubeconfigError struct{ msg string }

func (e *serverKubeconfigError) Error() string { return e.msg }

func serverKubeconfigErrorf(format string, args ...any) error {
	return &serverKubeconfigError{msg: fmt.Sprintf(format, args...)}
}

// kubeUserSettings are the only settings accepted in the user entry of a
// kubeconfig received from the API: credentials carried by the file itself.
var kubeUserSettings = []string{"client-certificate-data", "client-key-data", "token"}

// vetKubeconfig refuses a kubeconfig that would do more than authenticate
// once merged. A kubeconfig is not passive data: "exec" and "auth-provider"
// make kubectl run a command on this machine, "tokenFile",
// "client-certificate" and "client-key" make it read local files. Neither the
// API nor whatever answers at the configured endpoint may plant such a
// setting. YAML anchors and aliases are refused as well: they could carry a
// setting past this check, or capture an alias of the file being updated.
func vetKubeconfig(cluster, user *yaml.Node) error {
	if cluster.Kind != yaml.MappingNode || user.Kind != yaml.MappingNode {
		return serverKubeconfigErrorf("Refusing the kubeconfig returned by the API: its cluster or user entry is not a plain mapping.")
	}
	if usesAnchors(cluster) || usesAnchors(user) {
		return serverKubeconfigErrorf("Refusing the kubeconfig returned by the API: it uses YAML anchors or aliases.")
	}
	var refused []string
	for i := 0; i+1 < len(user.Content); i += 2 {
		key, value := user.Content[i], user.Content[i+1]
		if key.Kind != yaml.ScalarNode || value.Kind != yaml.ScalarNode || !slices.Contains(kubeUserSettings, key.Value) {
			refused = append(refused, strconv.Quote(key.Value))
		}
	}
	if len(refused) > 0 {
		return serverKubeconfigErrorf("Refusing the kubeconfig returned by the API: its user entry sets %s. "+
			"Only credentials carried by the file itself are accepted (%s), because other settings can make kubectl run commands or read files on this machine. "+
			"Nothing was written. Run \"hikube kubernetes get-cluster-kubeconfig\" to inspect what the API returns.",
			strings.Join(refused, ", "), strings.Join(kubeUserSettings, ", "))
	}
	return nil
}

func usesAnchors(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return true
	}
	for _, child := range n.Content {
		if usesAnchors(child) {
			return true
		}
	}
	return false
}

// mergeKubeconfig adds the cluster described by incoming to the existing
// kubeconfig (which may be empty) under the given names, replacing entries of
// the same names. It works on the YAML tree so that everything else in the
// file, comments included, is preserved. It reports whether the context is
// new. The incoming kubeconfig is vetted first, see vetKubeconfig.
func mergeKubeconfig(existing, incoming []byte, names kubeNames, setCurrent bool) ([]byte, bool, error) {
	var src yaml.Node
	if err := yaml.Unmarshal(incoming, &src); err != nil {
		return nil, false, serverKubeconfigErrorf("the kubeconfig returned by the API is not valid YAML: %v", err)
	}
	srcRoot := documentRoot(&src)
	if srcRoot == nil || srcRoot.Kind != yaml.MappingNode {
		return nil, false, serverKubeconfigErrorf("the kubeconfig returned by the API is empty")
	}

	// Pick the context the API marked as current, else the first one.
	contexts := mapValue(srcRoot, "contexts")
	if contexts == nil || len(contexts.Content) == 0 {
		return nil, false, serverKubeconfigErrorf("the kubeconfig returned by the API has no context")
	}
	current := ""
	if n := mapValue(srcRoot, "current-context"); n != nil {
		current = n.Value
	}
	ctxEntry := namedItem(contexts, current)
	if ctxEntry == nil {
		ctxEntry = contexts.Content[0]
	}
	ctxBody := mapValue(ctxEntry, "context")
	if ctxBody == nil {
		return nil, false, serverKubeconfigErrorf("the kubeconfig returned by the API has an empty context")
	}
	clusterBody := entryBody(srcRoot, "clusters", "cluster", scalarOf(mapValue(ctxBody, "cluster")))
	userBody := entryBody(srcRoot, "users", "user", scalarOf(mapValue(ctxBody, "user")))
	if clusterBody == nil || userBody == nil {
		return nil, false, serverKubeconfigErrorf("the kubeconfig returned by the API does not define the cluster and user of its context")
	}
	if err := vetKubeconfig(clusterBody, userBody); err != nil {
		return nil, false, err
	}

	var dst yaml.Node
	if len(bytes.TrimSpace(existing)) > 0 {
		if err := yaml.Unmarshal(existing, &dst); err != nil {
			return nil, false, fmt.Errorf("not a valid kubeconfig, refusing to modify it: %w", err)
		}
	}
	root := documentRoot(&dst)
	if root == nil {
		root = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		dst = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
		mapSet(root, "apiVersion", scalarNode("v1"))
		mapSet(root, "kind", scalarNode("Config"))
	}
	if root.Kind != yaml.MappingNode {
		return nil, false, errors.New("not a valid kubeconfig, refusing to modify it")
	}

	newContext := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	mapSet(newContext, "cluster", scalarNode(names.entry))
	mapSet(newContext, "user", scalarNode(names.entry))
	if ns := mapValue(ctxBody, "namespace"); ns != nil && ns.Value != "" {
		mapSet(newContext, "namespace", scalarNode(ns.Value))
	}

	upsert(root, "clusters", "cluster", names.entry, clusterBody)
	upsert(root, "users", "user", names.entry, userBody)
	added := upsert(root, "contexts", "context", names.context, newContext)
	if setCurrent || mapValue(root, "current-context") == nil {
		mapSet(root, "current-context", scalarNode(names.context))
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&dst); err != nil {
		return nil, false, err
	}
	if err := enc.Close(); err != nil {
		return nil, false, err
	}
	return buf.Bytes(), added, nil
}

func documentRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		return doc.Content[0]
	}
	return nil
}

func scalarNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func scalarOf(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return n.Value
}

// mapValue returns the value of key in a YAML mapping, or nil.
func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// mapSet sets key in a YAML mapping, keeping the position of an existing key.
func mapSet(m *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, scalarNode(key), value)
}

// namedItem returns the item of a sequence whose "name" is name, or nil.
func namedItem(seq *yaml.Node, name string) *yaml.Node {
	if seq == nil || seq.Kind != yaml.SequenceNode || name == "" {
		return nil
	}
	for _, item := range seq.Content {
		if n := mapValue(item, "name"); n != nil && n.Value == name {
			return item
		}
	}
	return nil
}

func entryBody(root *yaml.Node, list, bodyKey, name string) *yaml.Node {
	return mapValue(namedItem(mapValue(root, list), name), bodyKey)
}

// upsert replaces or appends the named entry of a kubeconfig list and reports
// whether it was appended.
func upsert(root *yaml.Node, list, bodyKey, name string, body *yaml.Node) bool {
	seq := mapValue(root, list)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		seq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		mapSet(root, list, seq)
	}
	if item := namedItem(seq, name); item != nil {
		mapSet(item, bodyKey, body)
		return false
	}
	item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	mapSet(item, bodyKey, body)
	mapSet(item, "name", scalarNode(name))
	seq.Content = append(seq.Content, item)
	return true
}

// writeFileAtomic replaces path with data through a temporary file in the
// same directory. An existing file keeps its permissions, a new one gets
// mode, and a symbolic link is followed rather than replaced.
func writeFileAtomic(path string, data []byte, mode fs.FileMode) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hikube-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
