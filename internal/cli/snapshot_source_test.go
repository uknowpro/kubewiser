package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/cluster"
)

func TestSnapshotSourceAcrossCollectionAndOfflineReports(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/version" && !strings.Contains(r.URL.Path, "/namespaces/team/") {
			t.Errorf("unexpected API request %s %s", r.Method, r.URL.Path)
		}
		switch {
		case r.URL.Path == "/version":
			io.WriteString(w, `{"gitVersion":"v1.35.0"}`)
		case strings.HasSuffix(r.URL.Path, "/services"):
			io.WriteString(w, `{"items":[{"metadata":{"name":"web","namespace":"team"},"spec":{"ports":[{"port":80}],"type":"ClusterIP"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/networkpolicies"):
			w.WriteHeader(http.StatusForbidden)
		default:
			io.WriteString(w, `{"items":[]}`)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	write := func(name string, contents []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	kubeconfig := write("config", []byte(fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: staged\n  cluster: {server: %s}\ncontexts:\n- name: selected\n  context: {cluster: staged}\n", server.URL)))
	snapshotPath := filepath.Join(dir, "saved.json")
	const clusterID = "inventory/시험-cluster"
	run := func(args ...string) []byte {
		t.Helper()
		var out, errs bytes.Buffer
		if code := Run(args, &out, &errs); code > 1 {
			t.Fatalf("%v exited %d: %s", args, code, &errs)
		}
		return out.Bytes()
	}
	var summary struct {
		Source cluster.SnapshotSource `json:"snapshot_source"`
		Gaps   []cluster.Gap          `json:"gaps"`
	}
	data := run("collect", "--kubeconfig", kubeconfig, "--context", "selected", "--namespace", "team",
		"--cluster-id", clusterID, "--qps", "10", "--output", snapshotPath)
	if err := json.Unmarshal(data, &summary); err != nil {
		t.Fatal(err)
	}
	server.Close()
	snapshotBytes, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(snapshotBytes))
	reportSource := summary.Source
	if reportSource.ClusterID != clusterID || reportSource.Context != "selected" || reportSource.Namespace != "team" ||
		reportSource.ServerVersion != "v1.35.0" || reportSource.SHA256 != digest ||
		reportSource.IncludeClusterResources == nil || *reportSource.IncludeClusterResources {
		t.Fatalf("collection source %+v", reportSource)
	}
	started, errStart := time.Parse(time.RFC3339Nano, reportSource.Started)
	finished, errEnd := time.Parse(time.RFC3339Nano, reportSource.Finished)
	if errStart != nil || errEnd != nil || started.Location() != time.UTC || finished.Location() != time.UTC || !finished.After(started) {
		t.Fatalf("collection interval %q to %q", reportSource.Started, reportSource.Finished)
	}
	if len(summary.Gaps) != 2 || summary.Gaps[0] != (cluster.Gap{Resource: "NetworkPolicy", Reason: "HTTP 403"}) {
		t.Fatalf("collection gaps %#v", summary.Gaps)
	}
	if bytes.Contains(snapshotBytes, []byte(digest)) {
		t.Fatal("snapshot contains its own file digest")
	}
	desired := write("desired.yaml", []byte("apiVersion: v1\nkind: Service\nmetadata: {name: web}\nspec: {ports: [{port: 80}], type: ClusterIP}\n"))
	for _, cmd := range [][]string{
		{"scan", "snapshot", "--target-version", "1.35", snapshotPath},
		{"scan", "network", "--snapshot", snapshotPath},
		{"diff", "--source", desired, "--snapshot", snapshotPath},
	} {
		var report struct {
			Source *cluster.SnapshotSource `json:"snapshot_source"`
		}
		if err := json.Unmarshal(run(cmd...), &report); err != nil || !reflect.DeepEqual(report.Source, &reportSource) {
			t.Fatalf("%v reported source %+v: %v", cmd, report.Source, err)
		}
	}
	for _, format := range []string{"text", "markdown", "html"} {
		data := run("scan", "snapshot", "--target-version", "1.35", "--format", format, "--lang", "ko", snapshotPath)
		if !bytes.Contains(data, []byte("스냅샷 출처")) || !bytes.Contains(data, []byte(digest)) || !bytes.Contains(data, []byte(clusterID)) {
			t.Fatalf("%s omitted snapshot evidence", format)
		}
	}
	if bytes.Contains(run("scan", "network", desired), []byte("snapshot_source")) {
		t.Fatal("manifest analysis reported a snapshot source")
	}

	modifiedBytes := append(snapshotBytes, '\n')
	modified := write("copy.json", modifiedBytes)
	var compared struct {
		Before struct {
			Source cluster.SnapshotSource `json:"snapshot_source"`
		} `json:"before_scope"`
		After struct {
			Source cluster.SnapshotSource `json:"snapshot_source"`
		} `json:"after_scope"`
	}
	if err := json.Unmarshal(run("compare", "network", "--before-snapshot", snapshotPath, "--after-snapshot", modified), &compared); err != nil {
		t.Fatal(err)
	}
	if compared.Before.Source.SHA256 != digest || compared.After.Source.SHA256 != fmt.Sprintf("%x", sha256.Sum256(modifiedBytes)) {
		t.Fatalf("comparison paired the wrong file digests: %+v", compared)
	}
}
