import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"node", write:false, jsx:"automatic", stdin:{
    contents:`export {columnSequence, splitColumns, moveDelta} from './features/overview/ui/postbox-columns';
      export * from './features/overview/widgets/health-checks';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"tsx",
  }});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}
const modules = load();

// The layout's move(): reorders the given ids among themselves from the stored order.
function move(order, id, delta, ids) {
  const known = order.filter(item => ids.includes(item));
  const next = [...known, ...ids.filter(item => !known.includes(item))];
  const from = next.indexOf(id);
  next.splice(from, 1);
  next.splice(from + delta, 0, id);
  return [...next, ...order.filter(item => !ids.includes(item))];
}

test("dashboard columns are one sequence split by a stored break", async () => {
  const {columnSequence, splitColumns, moveDelta} = await modules;
  const columns = [[{id:"glance"}, {id:"activity"}], [{id:"draft"}, {id:"health"}]];
  let order = [];
  const state = {ordered: ids => [...order.filter(id => ids.includes(id)), ...ids.filter(id => !order.includes(id))]};
  const hidden = new Set();
  const isHidden = id => hidden.has(id);
  const sequence = () => columnSequence(state, columns, "|");
  assert.deepEqual(sequence(), ["glance", "activity", "|", "draft", "health"]);
  assert.deepEqual(splitColumns(sequence(), "|", isHidden), [["glance", "activity"], ["draft", "health"]]);

  // Down from the bottom of the first column: the top of the second.
  assert.equal(moveDelta(sequence(), "activity", 1, "|", isHidden), 1);
  order = move(order, "activity", 1, sequence());
  assert.deepEqual(splitColumns(sequence(), "|", isHidden), [["glance"], ["activity", "draft", "health"]]);
  // Up from the top of the second column: the bottom of the first.
  order = move(order, "activity", moveDelta(sequence(), "activity", -1, "|", isHidden), sequence());
  assert.deepEqual(splitColumns(sequence(), "|", isHidden), [["glance", "activity"], ["draft", "health"]]);

  // Hidden boxes keep their place and are skipped when moving.
  hidden.add("draft");
  assert.deepEqual(splitColumns(sequence(), "|", isHidden), [["glance", "activity"], ["health"]]);
  assert.equal(moveDelta(sequence(), "health", -1, "|", isHidden), -2);
  order = move(order, "health", -2, sequence());
  assert.deepEqual(sequence(), ["glance", "activity", "health", "|", "draft"]);
  hidden.delete("draft");
  assert.deepEqual(splitColumns(sequence(), "|", isHidden), [["glance", "activity", "health"], ["draft"]]);

  // Nothing moves past either end.
  assert.equal(moveDelta(sequence(), "glance", -1, "|", isHidden), 0);
  assert.equal(moveDelta(sequence(), "draft", 1, "|", isHidden), 0);
  // A box the stored order does not know yet joins the end of the second column.
  columns[1].push({id:"analytics"});
  assert.deepEqual(splitColumns(sequence(), "|", isHidden)[1], ["draft", "analytics"]);
  // Without a break every box stays in the first column.
  assert.deepEqual(splitColumns(["a", "b"], "|", isHidden), [["a", "b"], []]);
});

test("site health rules rate each source", async () => {
  const checks = await modules;
  const health = (schema, database = {engine:"mariadb", server_version:"11.4.2"}) => ({schema, database});
  assert.equal(checks.schemaCheck(health({version:229, required:229, dirty:false})).level, "good");
  assert.equal(checks.schemaCheck(health({version:230, required:229, dirty:false})).level, "critical");
  assert.equal(checks.schemaCheck(health({version:229, required:229, dirty:true})).message, "Version {version} is marked dirty. Repair it before the next migration.");
  assert.deepEqual(checks.databaseCheck(health({version:1, required:1, dirty:false})).values, {engine:"MariaDB", version:"11.4.2"});

  const now = Date.parse("2026-11-28T12:00:00Z");
  const backup = (items, configured = true, available = true) => checks.backupsCheck({configured, available, items}, now);
  assert.equal(backup([], false).level, "recommended");
  assert.equal(backup([], true, false).level, "critical");
  assert.equal(backup([{state:"complete", this_site:false, created_at:"2026-11-27T00:00:00Z"}]).message, "No backup manifest for this site yet.");
  const recent = backup([{state:"complete", this_site:true, created_at:"2026-11-10T00:00:00Z"}, {state:"complete", this_site:true, created_at:"2026-11-27T00:00:00Z"}, {state:"incomplete", this_site:true}]);
  assert.deepEqual([recent.level, recent.at], ["good", "2026-11-27T00:00:00Z"]);
  assert.equal(backup([{state:"complete", this_site:true, created_at:"2026-11-20T00:00:00Z"}]).level, "recommended");

  const worker = {worker_id:"w", reported_at:"2026-11-28T11:00:00Z", transport:{configuration:"smtp"}};
  assert.equal(checks.mailCheck({checked_at:worker.reported_at, counts:{}, workers:[]}).level, "recommended");
  assert.equal(checks.mailCheck({checked_at:worker.reported_at, counts:{}, workers:[{...worker, transport:{configuration:"none"}}]}).message, "The mail workers have no transport configured.");
  assert.deepEqual(checks.mailCheck({checked_at:worker.reported_at, counts:{unknown:1}, workers:[worker]}).values, {unknown:1, failed:0});
  assert.deepEqual(checks.mailCheck({checked_at:worker.reported_at, counts:{accepted:4}, workers:[worker, worker]}), {level:"good", message:"Workers reporting: {count}", values:{count:2}});

  const yesterday = {...worker, reported_at:"2026-11-27T11:00:00Z"};
  const idle = {...worker, transport:{configuration:"none"}};
  assert.equal(checks.mailCheck({checked_at:worker.reported_at, counts:{}, workers:[yesterday]}).level, "recommended");
  assert.equal(checks.mailCheck({checked_at:worker.reported_at, counts:{}, workers:[yesterday,idle]}).level, "recommended");
  const current = {...worker, reported_at:"2026-11-28T11:04:00Z"};
  assert.deepEqual(checks.mailCheck({checked_at:current.reported_at, counts:{}, workers:[yesterday,idle,current]}).values, {count:1});
  assert.equal(checks.themeCheck({active:null}).message, "The built-in default theme");
  assert.deepEqual(checks.themeCheck({active:{id:"garden", version:"1.4.0"}}).values, {theme:"garden", version:"1.4.0"});
  assert.equal(checks.tracesCheck({enabled:false, items:[]}).message, "Sampling is off.");
  assert.equal(checks.tracesCheck({enabled:false, items:[{}]}).message, "Sampling is off.");
  assert.deepEqual(checks.tracesCheck({enabled:true, items:[{}, {}]}).values, {count:2});
  assert.equal(checks.publicationsCheck({items:[]}, 30).level, "good");
  assert.deepEqual(checks.publicationsCheck({items:[{}], next:"x"}, 30), {level:"critical", message:"Failed in the last {days} days: {count}", values:{days:30, count:"1+"}});
});
