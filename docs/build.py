"""Builds docs/index.html from results/. Run from the repository root."""
import html, json, pathlib

d = json.loads(pathlib.Path("results/results.json").read_text())
S = [
    ("deep", "Delivered orders, page 2,000",
     "OFFSET made PostgreSQL sort 2.5 million rows, using disk, and throw away the first 99,950. The new query continues after the last row seen, so page 2,000 costs the same as page 1."),
    ("week", "One week of orders",
     "The old filter converted created_at to a date on every row, so no index could help. A plain range on the column lets the index jump to the right week."),
    ("email", "Email search",
     "LIKE '%term%' read all 100,000 customers and then all 3 million orders. A trigram index finds the 14 matching customers, and a second index finds their orders."),
    ("status", "Pending orders, first page",
     "Only 3% of orders are pending, but every row was read twice: once for the count and once for the page. An index on status and date returns the newest 50 directly."),
]
ms = lambda v: f"{v:,.0f}" if v >= 20 else f"{v:.1f}" if v >= 10 else f"{v:.2f}"
lat = d["latency"]
top = max(lat[k]["v1_no_index"]["p50_ms"] for k, *_ in S)
bars = "".join(
    f'<li><h3>{n}</h3>' + "".join(
        f'<div class="bar {c}"><i style="width:{lat[k][v]["p50_ms"] / top * 60:.2f}%"></i><span>{ms(lat[k][v]["p50_ms"])} ms {w}</span></div>'
        for c, v, w in (("old", "v1_no_index", "before"), ("new", "v2_indexed", "after")))
    + "</li>" for k, n, _ in S)
grid = "".join(
    f'<tr><th scope="row" class="name">{n}</th>' + "".join(
        f'<td{" class=win" if v == "v2_indexed" else ""}>{ms(lat[k][v]["p50_ms"])}</td>'
        for v in ("v1_no_index", "v1_indexed", "v2_no_index", "v2_indexed")) + "</tr>" for k, n, _ in S)
cases = ""
for k, n, why in S:
    a, b, la, lb = lat[k]["v1_no_index"], lat[k]["v2_indexed"], d["load"][k]["v1_no_index"], d["load"][k]["v2_indexed"]
    plans = "".join(
        f'<details><summary>EXPLAIN ANALYZE, {w}</summary><pre tabindex="0">{html.escape(pathlib.Path(f"results/plans/{k}_{w}.txt").read_text().strip())}</pre></details>'
        for w in ("before", "after"))
    cases += f"""<article><h3>{n}</h3><p>{html.escape(why)}</p>
<table><thead><tr><th></th><th>Before</th><th>After</th></tr></thead><tbody>
<tr><th scope="row">Median</th><td>{ms(a['p50_ms'])} ms</td><td>{ms(b['p50_ms'])} ms</td></tr>
<tr><th scope="row">95th percentile</th><td>{ms(a['p95_ms'])} ms</td><td>{ms(b['p95_ms'])} ms</td></tr>
<tr><th scope="row">Requests per second, 8 at once</th><td>{la['requests_per_second']:.1f}</td><td>{lb['requests_per_second']:,.0f}</td></tr>
</tbody></table>{plans}</article>"""
idx = sum(d["index_bytes"].values()) / 1e6
page = pathlib.Path("docs/template.html").read_text()
for key, val in {
    "BARS": bars, "GRID": grid, "CASES": cases, "IDX": f"{idx:.0f}", "TABLE": f"{d['orders_bytes'] / 1e6:.0f}",
    "INS0": f"{d['insert_ms']['no_index'] / 1000:.2f}", "INS1": f"{d['insert_ms']['indexed'] / 1000 + 1e-9:.2f}",
}.items():
    page = page.replace("{{" + key + "}}", val)
pathlib.Path("docs/index.html").write_text(page)
