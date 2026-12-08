package host_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAdminIndependentHostBuild(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate host source")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	dir := t.TempDir()
	sums, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), sums, 0600); err != nil {
		t.Fatal(err)
	}
	module := "module admin-consumer.example\n\ngo 1.27.4\n\nrequire github.com/RCooLeR/Pressprout v0.0.0\n\nreplace github.com/RCooLeR/Pressprout => " + filepath.ToSlash(root) + "\n"
	source := `package main
import("context";"crypto/sha256";"encoding/hex";"encoding/json";"os";"testing/fstest";"github.com/RCooLeR/Pressprout/pkg/host";"github.com/RCooLeR/Pressprout/modules/commerce/catalog")
func main(){
 metadata,err:=host.DescribeAdminModules(catalog.Register);if err!=nil{panic(err)}
 var owner any
 for _,module:=range metadata.Modules{if module.Package.ID==catalog.ModuleID{owner=module.Package}}
 files:=fstest.MapFS{};assets:=[]map[string]any{}
 for _,name:=range []string{"admin.js","admin.css","third-party-licenses.txt"}{data:=[]byte("independent host");sum:=sha256.Sum256(data);files[name]=&fstest.MapFile{Data:data};assets=append(assets,map[string]any{"path":name,"size":len(data),"sha256":hex.EncodeToString(sum[:])})}
 raw,err:=json.Marshal(map[string]any{"api":"pressprout.admin","version":1,"owners":[]any{owner},"spa_prefixes":[]string{"articles"},"files":assets});if err!=nil{panic(err)}
 files["admin-bundle.json"]=&fstest.MapFile{Data:raw}
 bundle,err:=host.LoadAdminBundle(files);if err!=nil{panic(err)}
 if err:=host.RunWithOptions(context.Background(),os.Args,os.Stdout,host.Options{Modules:[]func(*extension.Builder)error{catalog.Register},Admin:bundle});err!=nil{panic(err)}
}
`
	source = strings.Replace(source, `"github.com/RCooLeR/Pressprout/pkg/host"`, `"github.com/RCooLeR/Pressprout/pkg/host";"github.com/RCooLeR/Pressprout/pkg/extension"`, 1)
	for name, data := range map[string]string{"go.mod": module, "main.go": source} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(dir, "desk-host")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=mod", "-o", binary, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("public admin host build: %v\n%s", err, output)
	}
	command := exec.CommandContext(t.Context(), binary, "module", "list")
	command.Dir = dir
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), `"id":"commerce.catalog"`) {
		t.Fatalf("public admin host registration: %v", err)
	}
}
