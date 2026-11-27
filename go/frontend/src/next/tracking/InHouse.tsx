// In-house reservations (phase 37j; the third sub tab of Reservation tracking, user 2026-11-25):
// every reservation of the V5 in-house extract (RESERVATION_GENERAL_VIEW WHERE
// RESV_STATUS='CHECKED IN') followed into OPERA Cloud: posted from the business date, checked
// in, in the V5 room, its share joined. `monitor inhouse` compares offline with the job store and
// the saved in-house read-back; Refresh from OPERA Cloud adds --refresh, which reads OPERA
// Cloud's in-house list and business date with GETs only. The extract is its own file (not the
// future reservations extract). This screen never changes OPERA Cloud: each row links to the
// step that fixes it.
import { Fragment, useEffect, useRef, useState } from "react";
import { App, errorText, failure, output, Result } from "../../api";
import {
  AboutLine,
  Hint,
  Pill,
  savedAt,
  useFileTimes,
  type Tone,
} from "../parts";
import { day, linkLabel, type Link } from "./Tracking";

type State =
  | "notPosted"
  | "checkInOpen"
  | "notInHouse"
  | "shareNotJoined"
  | "differs"
  | "extra"
  | "notRead"
  | "inHouse"
  | "stayOver";
type InLink = Link | "shares";

interface Field {
  name: string;
  v5: string;
  oc: string;
  same: boolean;
}
interface Row {
  state: State;
  v5Id?: string;
  v5Confirmation?: string;
  ocId?: string;
  ocConfirmation?: string;
  room: string;
  arrival: string;
  departure: string;
  shareId?: string;
  issue: string;
  next?: string;
  link?: InLink;
  fields: Field[];
}
interface InHouseOut {
  businessDate?: string;
  read?: { readAt: string; run?: string; count: number; businessDate?: string };
  resorts: string[];
  summary: {
    inV5: number;
    otherStatus: number;
    inHouseOc: number;
    ok: number;
    needAttention: number;
    staysOver: number;
    notRead: number;
    byState: Record<State, number>;
  };
  rows: Row[];
  out: string;
  key?: { column: string; warning?: string };
}

const stateText: Record<State, string> = {
  notPosted: "Not posted",
  checkInOpen: "Not checked in",
  notInHouse: "Not in house in OPERA Cloud",
  shareNotJoined: "Share not joined",
  differs: "Discrepancy",
  extra: "Only in OPERA Cloud",
  notRead: "Not read yet",
  inHouse: "In house",
  stayOver: "Stay over (not migrated)",
};
const stateTone: Record<State, Tone> = {
  notPosted: "bad",
  checkInOpen: "bad",
  notInHouse: "bad",
  shareNotJoined: "warn",
  differs: "warn",
  extra: "warn",
  notRead: "idle",
  inHouse: "ok",
  stayOver: "idle",
};
const attention: State[] = [
  "notPosted",
  "checkInOpen",
  "notInHouse",
  "shareNotJoined",
  "differs",
  "extra",
];
const n = (x: number) => x.toLocaleString("en-US");
const rowKey = (r: Row) =>
  r.state +
  "|" +
  (r.v5Id ?? "") +
  "|" +
  (r.v5Confirmation ?? "") +
  "|" +
  (r.ocId ?? "");

export default function InHouse(props: {
  active: boolean;
  round: number;
  onGo: (link: Link) => void;
  onShares: () => void;
}) {
  const [extract, setExtract] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [out, setOut] = useState<InHouseOut>();
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  const [show, setShow] = useState<"attention" | "all" | State>("attention");
  const [text, setText] = useState("");
  const [open, setOpen] = useState("");
  const [saved, setSaved] = useState("");

  useEffect(() => {
    App.InHouseFile()
      .then((p) => setExtract(p ?? ""))
      .catch(() => undefined)
      .finally(() => setLoaded(true));
  }, []);

  const run = async (label: string, f: () => Promise<Result>) => {
    setBusy(label);
    setErr("");
    try {
      const r = await f();
      const stop = failure(r);
      if (stop) setErr(stop);
      else {
        setOut(output<InHouseOut>(r));
        setOpen("");
      }
    } catch (e) {
      setErr(errorText(e));
    }
    setBusy("");
  };
  const compare = (file = extract) => run("Comparing", () => App.InHouse(file));
  const refresh = () =>
    run("Reading OPERA Cloud", () => App.InHouseRefresh(extract));

  // Compare (offline) once per extract and round, when the tab is open.
  const ranFor = useRef("");
  useEffect(() => {
    const key = extract + "|" + props.round;
    if (props.active && loaded && extract && !busy && ranFor.current !== key) {
      ranFor.current = key;
      compare();
    }
  }, [props.active, loaded, extract, props.round, busy]);

  const choose = async () => {
    try {
      const p = await App.OpenExtract(
        "V5 in-house extract (RESV_STATUS CHECKED IN)",
        extract,
      );
      if (!p) return;
      await App.SetInHouseFile(p);
      setOut(undefined);
      setExtract(p);
    } catch (e) {
      setErr(errorText(e));
    }
  };

  const [extractAt] = useFileTimes([extract], out);
  const s = out?.summary;
  const rows = (out?.rows ?? []).filter((r) => {
    if (show === "attention" && !attention.includes(r.state)) return false;
    if (show !== "attention" && show !== "all" && r.state !== show)
      return false;
    const q = text.trim();
    if (!q) return true;
    return [r.v5Id, r.v5Confirmation, r.ocId, r.ocConfirmation, r.room].some(
      (x) => x && x.includes(q),
    );
  });
  // Export CSV: the rows shown (filter and search applied), V5 and OPERA Cloud confirmation and
  // status. CONFIRMATION_NO first, so the file goes into Reservation utilities as it is.
  const exportCSV = async () => {
    setSaved("");
    try {
      const name =
        "inhouse-" + show + ".csv";
      const path = await App.SaveCSV("Export the reservations shown", name, extract);
      if (!path) return;
      const ocStatus = (r: Row) => {
        const v = r.fields?.find((f) => f.name === "Status")?.oc ?? "";
        return v === "—" ? "" : v;
      };
      const k = await App.InHouseSaveCSV(
        path,
        rows.map((r) => ({
          v5Confirmation: r.v5Confirmation ?? "",
          v5Id: r.v5Id ?? "",
          ocConfirmation: r.ocConfirmation ?? "",
          state: stateText[r.state] ?? r.state,
          ocStatus: ocStatus(r),
          issue: r.issue,
        })),
      );
      setSaved(n(k) + (k === 1 ? " reservation" : " reservations") + " saved to " + path);
    } catch (e) {
      setSaved(errorText(e));
    }
  };
  const tone: Tone = err
    ? "bad"
    : !s || busy
      ? "idle"
      : s.needAttention
        ? "bad"
        : s.notRead || !out?.read
          ? "warn"
          : "ok";
  const go = (l: InLink) => (l === "shares" ? props.onShares() : props.onGo(l));

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div>
        <h1>
          In-house reservations
          <Hint text="Every guest in house in V5 (the in-house extract: RESERVATION_GENERAL_VIEW with RESV_STATUS CHECKED IN), followed until it is in house in OPERA Cloud in the V5 room, with its share joined. OPERA Cloud's arrival is the business date of the post (earlier nights are not migrated); a stay departing on or before the business date is not migrated. Refresh from OPERA Cloud reads the in-house list and the business date (GETs only). This screen never changes OPERA Cloud." />
        </h1>
        <AboutLine
          items={[
            extract && (
              <span title={extract}>
                V5 in-house extract {extract.split(/[\\/]/).pop()}
              </span>
            ),
            extractAt && savedAt(extractAt),
            out?.businessDate && "Business date " + day(out.businessDate),
            out && out.resorts.length > 0 && "Resort " + out.resorts.join(", "),
            out && <span title={out.out}>Files in {out.out}</span>,
          ]}
        />
      </div>

      <section className={"av-card av-banner " + tone} aria-live="polite">
        <div className="av-banner-top">
          <h2 style={{ margin: 0 }}>In-house comparison</h2>
          <div className="av-refresh">
            <button
              type="button"
              className="n-btn"
              onClick={choose}
              disabled={!!busy}
            >
              {extract ? "Change extract" : "Choose extract"}
            </button>
            {extract && (
              <button
                type="button"
                className="n-btn av-refresh-btn"
                onClick={refresh}
                disabled={!!busy}
                title="Read the reservations OPERA Cloud has in house and its business date (GETs only), save them, then compare. Nothing is sent."
              >
                Refresh from OPERA Cloud
              </button>
            )}
            {out && (
              <span>
                {out.read
                  ? "Read " + new Date(out.read.readAt).toLocaleString()
                  : "OPERA Cloud not read yet"}
              </span>
            )}
          </div>
        </div>
        {!extract && loaded && (
          <div className="n-row">
            Choose the V5 in-house extract (.csv or .xlsx of
            RESERVATION_GENERAL_VIEW, RESV_STATUS CHECKED IN).
          </div>
        )}
        {busy && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
          </div>
        )}
        {err && !busy && (
          <div className="n-row">
            <span>{err}</span>
            {extract && (
              <button type="button" className="n-btn" onClick={() => compare()}>
                Compare again
              </button>
            )}
          </div>
        )}
        {s && !busy && (
          <>
            <h2 style={{ margin: 0 }}>
              {n(s.inV5)} in house in V5 ·{" "}
              {out?.read
                ? n(s.inHouseOc) + " in house in OPERA Cloud"
                : "OPERA Cloud not read"}{" "}
              ·{" "}
              {s.needAttention
                ? n(s.needAttention) + " need attention"
                : "nothing needs attention"}
            </h2>
            <div className="n-dim">
              {n(s.ok)} in house as in V5
              {s.staysOver > 0 && (
                <> · {n(s.staysOver)} stays over (not migrated)</>
              )}
              {s.notRead > 0 && (
                <> · {n(s.notRead)} checked in since the last read</>
              )}
              {s.otherStatus > 0 && (
                <> · {n(s.otherStatus)} lines with another status, not judged</>
              )}
            </div>
            {out?.key?.warning && (
              <div className="n-msg">{out.key.warning}</div>
            )}
          </>
        )}
      </section>

      {s && (
        <section className="n-card" aria-label="In-house reservations">
          <div className="n-row" style={{ flexWrap: "wrap", gap: 12 }}>
            <label>
              Show{" "}
              <select
                value={show}
                onChange={(e) => (
                  setShow(e.target.value as typeof show),
                  setOpen("")
                )}
              >
                <option value="attention">
                  Need attention ({n(s.needAttention)})
                </option>
                <option value="all">All ({n(out?.rows.length ?? 0)})</option>
                {(Object.keys(stateText) as State[])
                  .filter((k) => s.byState[k])
                  .map((k) => (
                    <option key={k} value={k}>
                      {stateText[k]} ({n(s.byState[k])})
                    </option>
                  ))}
              </select>
            </label>
            <label>
              V5 / OPERA Cloud ID or room{" "}
              <input
                type="search"
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
            </label>
            <span className="n-dim">
              Showing {n(rows.length)} of {n(out?.rows.length ?? 0)}
            </span>
            <button
              type="button"
              className="n-btn"
              onClick={exportCSV}
              disabled={rows.length === 0 || !!busy}
              title="Saves the reservations shown (this filter and search) to a CSV file: V5 confirmation (CONFIRMATION_NO), V5 RESV_NAME_ID, OPERA Cloud confirmation, state, OPERA Cloud status and issue. The file can be chosen as is in Reservation utilities (Check in, Cancel)."
            >
              Export CSV ({n(rows.length)})
            </button>
            {saved && <span className="n-dim">{saved}</span>}
          </div>
          {rows.length === 0 ? (
            <p>
              {show === "attention" && !text
                ? "Every in-house reservation is in house in OPERA Cloud as in V5."
                : "Nothing here."}
            </p>
          ) : (
            <div className="n-tablebox">
              <table className="n-table">
                <thead>
                  <tr>
                    <th>V5</th>
                    <th>OPERA Cloud</th>
                    <th>Room</th>
                    <th>Stay</th>
                    <th>State</th>
                    <th>Reason</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => {
                    const k = rowKey(r);
                    const isOpen = open === k;
                    const toggle = () => setOpen(isOpen ? "" : k);
                    return (
                      <Fragment key={k}>
                        <tr
                          className={isOpen ? "sel" : ""}
                          onClick={toggle}
                          style={{ cursor: "pointer" }}
                        >
                          <td className="mono">
                            <button
                              type="button"
                              className="n-linkbtn"
                              aria-expanded={isOpen}
                              onClick={(e) => (e.stopPropagation(), toggle())}
                            >
                              {r.v5Confirmation || r.v5Id || "—"}
                            </button>
                          </td>
                          <td className="mono n-dim">
                            {r.ocConfirmation || r.ocId || "—"}
                          </td>
                          <td className="mono">{r.room}</td>
                          <td style={{ whiteSpace: "nowrap" }}>
                            {day(r.arrival, false)} – {day(r.departure)}
                          </td>
                          <td>
                            <Pill tone={stateTone[r.state]}>
                              {stateText[r.state]}
                            </Pill>
                          </td>
                          <td>{r.issue}</td>
                        </tr>
                        {isOpen && (
                          <tr>
                            <td colSpan={6}>
                              <Detail r={r} onGo={go} />
                            </td>
                          </tr>
                        )}
                      </Fragment>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}
    </div>
  );
}

function Detail(props: { r: Row; onGo: (l: InLink) => void }) {
  const r = props.r;
  const date = (f: Field, v: string) =>
    (f.name === "Arrival" || f.name === "Departure") && v !== "—" ? day(v) : v;
  return (
    <div
      style={{
        display: "flex",
        flexDirection: "column",
        gap: 10,
        padding: "4px 0 8px",
      }}
    >
      <table className="n-table">
        <thead>
          <tr>
            <th>Field</th>
            <th>V5 extract</th>
            <th>OPERA Cloud</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {r.fields.map((f) => {
            const absent = f.oc === "—";
            return (
              <tr key={f.name}>
                <td>{f.name}</td>
                <td className="mono">{date(f, f.v5)}</td>
                <td className={"mono" + (f.same || absent ? "" : " n-diff")}>
                  {date(f, f.oc)}
                </td>
                <td>
                  {absent ? (
                    <Pill tone="idle">Not read</Pill>
                  ) : f.same ? (
                    <Pill tone="ok">Same</Pill>
                  ) : (
                    <Pill tone="bad">Discrepancy</Pill>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {r.shareId && <div className="n-dim">V5 share {r.shareId}</div>}
      {r.next && (
        <div className="n-next">
          <strong>Next step</strong>
          <span>{r.next}</span>
        </div>
      )}
      {r.link && r.link !== "cloud" && (
        <div className="n-row">
          <button
            type="button"
            className="n-btn primary"
            onClick={() => props.onGo(r.link!)}
          >
            {r.link === "shares"
              ? "Go to Shares reservation"
              : linkLabel[r.link]}
          </button>
        </div>
      )}
    </div>
  );
}
