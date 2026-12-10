package extension_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestPublicAggregateIndependentConsumer(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sums, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), sums, 0600); err != nil {
		t.Fatal(err)
	}
	module := "module example.invalid/public-view-consumer\n\ngo 1.27.5\n\nrequire github.com/RCooLeR/Pressprout v0.0.0\nreplace github.com/RCooLeR/Pressprout => " + strconv.Quote(root) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(module), 0600); err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf(`package consumer

import (
 "context"
 "encoding/json"
 "os"
 "testing"

 "github.com/google/uuid"
 "github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestConsumer(t *testing.T){
 handlers:=extension.Handlers{
  Management:map[string]extension.ManagementCommand{},
  Aggregates:map[string]extension.AggregateValidator{"example.public-view.records":func(context.Context,extension.AggregateSnapshot)error{return nil}},
  PublicAggregates:map[string]extension.PublicAggregatePresenter{"example.offer":func(_ context.Context,input extension.PublicAggregateInput)(extension.PublicAggregateView,error){
   return extension.PublicAggregateView{ApprovedRevision:"1",SourceAggregateVersion:"9007199254740993",Rows:[]extension.PublicAggregateRow{{ID:input.RecordID,Text:"SKU",Money:&extension.PublicMoney{AmountMinor:"0",Currency:"UAH",Exponent:2}}}},nil
  }},
 }
 for _,id:=range []string{"example.public-view.save","example.public-view.purge"}{
  handlers.Management[id]=func(context.Context,extension.ManagementInput)(extension.AggregateChange,error){return extension.AggregateChange{PrivateData:json.RawMessage("{}"),PublicData:json.RawMessage("{}")},nil}
 }
 builder:=extension.NewBuilder()
 if err:=builder.ModuleWithHandlers(os.DirFS(%s),handlers);err!=nil{t.Fatal(err)}
 registry,err:=builder.Build();if err!=nil{t.Fatal(err)}
 view,err:=registry.PresentPublicAggregate(t.Context(),"example.offer",1,extension.PublicAggregateInput{RecordID:uuid.New(),Locale:"uk",PublicData:json.RawMessage("{}")})
 if err!=nil||view.Rows[0].Money.AmountMinor!="0"||view.SourceAggregateVersion!="9007199254740993"{t.Fatal("independent consumer lost typed exact values",err)}
}
`, strconv.Quote(filepath.Join(root, "pkg", "extension", "testdata", "public-aggregate")))
	if err := os.WriteFile(filepath.Join(dir, "consumer_test.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), goTool, "test", "-mod=mod", ".")
	command.Dir = dir
	command.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("independent public SDK consumer: %v\n%s", err, output)
	}
}
