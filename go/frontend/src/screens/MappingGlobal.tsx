import { useMemo, useState } from "react";
import { catalogue } from "../wailsjs/go/models";
import { Info } from "../components";
import { Doc, removeV5, setCloud } from "./mappingModel";

export const globalFile = "HotelPreferencesGlobalMapping.json";

// A Global file keeps no Y or N key without preferences.
const prune = (d: Doc): Doc =>
  ({ ...d, collection: d.collection.filter((e) => e.v5.length > 0) }) as Doc;

// Preference Global flag (HotelPreferencesGlobalMapping, decisions.md 2026-11-23): each OPERA Cloud
// preference is posted with its code's Global flag, loaded with the cloud lists. A row set to Y or
// N here overrides it for this hotel; loading the cloud lists again never changes this file.
// cloud is the cloud preferences as "GROUP|CODE" items with their flag.
export default function MappingGlobal(props: {
  draft: Doc;
  cloud: catalogue.Item[];
  readOnly: boolean;
  onChange: (d: Doc, note?: string) => void;
}) {
  const { draft, cloud, readOnly } = props;
  const [filter, setFilter] = useState("");
  const [onlySet, setOnlySet] = useState(false);

  // key -> Y or N, from the file
  const override = useMemo(() => {
    const m = new Map<string, string>();
    draft.collection.forEach((e) => e.v5.forEach((k) => m.set(k, e.cloud)));
    return m;
  }, [draft]);
  const known = useMemo(() => new Set(cloud.map((c) => c.code)), [cloud]);
  // Keys of the file that are no cloud preference: shown so they can be removed.
  const stray = [...override.keys()]
    .filter((k) => cloud.length > 0 && !known.has(k))
    .sort();

  const set = (key: string, v: string) => {
    const from = override.get(key);
    if (v === "") {
      if (from)
        props.onChange(
          prune(removeV5(draft, key, from)),
          `${key}: OPERA Cloud's flag`,
        );
      return;
    }
    props.onChange(
      prune(setCloud(draft, [key], v)),
      `${key}: ${v === "Y" ? "global" : "not global"}`,
    );
  };

  const f = filter.trim().toUpperCase();
  const rows = cloud
    .filter(
      (c) =>
        !f ||
        c.code.toUpperCase().includes(f) ||
        (c.description ?? "").toUpperCase().includes(f),
    )
    .filter((c) => !onlySet || override.has(c.code));
  const flag = (g?: boolean) =>
    g === undefined ? "—" : g ? "Global" : "Not global";

  return (
    <>
      <div className="row" style={{ marginBottom: 10, gap: 12 }}>
        <span>Filter</span>
        <input
          title="filter by group, code or description"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
        <label className="row" style={{ gap: 4 }}>
          <input
            type="checkbox"
            checked={onlySet}
            onChange={(e) => setOnlySet(e.target.checked)}
          />{" "}
          only overridden
        </label>
        {cloud.length > 0 && !cloud.some((c) => c.global !== undefined) && (
          <span className="badge warn">
            the cloud lists hold no Global flags: load them again
          </span>
        )}
      </div>
      <div className="tablewrap">
        <table>
          <thead>
            <tr>
              <th className="ochead">OC Group</th>
              <th className="ochead">OC Code</th>
              <th>Description</th>
              <th>
                OPERA Cloud
                <Info text="The Global flag of the code's template preference, read when the cloud lists are loaded. — = not known (the code has no template preference): sent as not global, with a warning." />
              </th>
              <th>
                Send as
                <Info text="Overrides OPERA Cloud's flag for this hotel. A preference posted with another flag than the code's is not shown in OPERA Cloud." />
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((c) => {
              const i = c.code.indexOf("|");
              const v = override.get(c.code) ?? "";
              return (
                <tr key={c.code}>
                  <td className="mono">{c.code.slice(0, i)}</td>
                  <td className="mono">{c.code.slice(i + 1)}</td>
                  <td>{c.description}</td>
                  <td>{flag(c.global)}</td>
                  <td>
                    <select
                      value={v}
                      disabled={readOnly}
                      onChange={(e) => set(c.code, e.target.value)}
                    >
                      <option value="">as OPERA Cloud</option>
                      <option value="Y">Y: global</option>
                      <option value="N">N: this hotel</option>
                    </select>
                  </td>
                </tr>
              );
            })}
            {cloud.length === 0 && (
              <tr>
                <td colSpan={5} className="sub">
                  No cloud preferences: load the cloud lists first.
                </td>
              </tr>
            )}
            {stray.map((k) => (
              <tr key={"stray" + k}>
                <td colSpan={3} className="mono">
                  {k}{" "}
                  <span className="badge warn">
                    not an OPERA Cloud preference
                  </span>
                </td>
                <td />
                <td>
                  {!readOnly && (
                    <button
                      className="b"
                      title="remove this entry"
                      onClick={() => set(k, "")}
                    >
                      ×
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
