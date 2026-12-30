# MAT-201 Rankings v2 — Score Prototype Decision Report

**Date:** 2026-12-30
**Scope:** Prototype comparison of the two candidate score functions specified in
`docs/superpowers/specs/2026-12-30-mat-201-rankings-v2-design.md`. Pure functions in
`internal/rankings/` — no DB, store, cache, or API wiring (that is the follow-up step).

## Candidates

| | Linear blend (`BlendScore`) | ELO (`EloScore`) |
|---|---|---|
| Formula | `0.7 × recent + 0.3 × career`, both normalized to [0,1]; recent = last 5 fights with geometric decay 0.8 | Standard ELO, K=32, baseline 1500; all ratings updated in fight order |
| Sparse guard | < 3 fights → career-only fallback | Baseline rating until history exists |
| Determinism | Order-field only, no wall-clock | Same |

Defaults: `DefaultBlendConfig()` = {RecentWeight 0.7, CareerWeight 0.3, Window 5, Decay 0.8, MinFights 3}; ELO {InitialRating 1500, KFactor 32}.

## Fixture matrix results (`internal/rankings/score_matrix_test.go`)

Rank orders observed (first = ranked highest):

| Fixture | Blend order | ELO order | Invariant held? |
|---|---|---|---|
| `form_beats_staleness` (equal lifetime points, opposite recent form) | [1 2] | [1 2] | ✅ both — in-form boxer first |
| `sparse_boxers` (2-fight boxer vs 8-fight 4W-4L) | [3 4] | [3 4] | ⚠️ see finding below |
| `veteran_vs_prospect` (declining vet vs rising prospect, equal points) | [6 5] | [6 5] | ✅ both — prospect first |
| `draw_heavy` (draw-rich histories) | [7 8] | [7 8] | ✅ finite, stable; win-side boxer first |

All scores finite (no NaN/Inf), ranking stable across repeated runs, and slice-order
independence verified (`TestBlendScore_OrderFieldNotSlicePosition`).

## Findings

1. **Both candidates satisfy the ticket's primary acceptance criterion** — two boxers with
   equal lifetime points but different recent form rank in the documented (in-form-first)
   order under both functions.
2. **Sparse-boxer artifact (blend)**: a 2-fight boxer with a 1W-1L record scores career-only
   0.5, which *outranks* an experienced 4W-4L boxer whose blend lands at ~0.46. The fallback
   prevents crashes but not the ranking artifact — normalization by fight count means few-fight
   boxers with lucky records float high. **This must be addressed in production wiring** (e.g.
   shrink career component toward baseline by fight count, or require MinFights before entering
   the ranked list at all). ELO shows the same first-place outcome here only because its
   baseline is generous; its ratings converge with experience, so the artifact is milder but
   not absent.
3. **No separating power observed between candidates** on these fixtures — both produce
   identical orders on all four. The differentiator will be behavior at scale (hundreds of
   boxers, long careers, rating volatility), which the fixture matrix cannot show.

## Recommendation

**Adopt the recency-weighted linear blend as the production score**, with the ELO kept behind
the same `Config`-driven interface as an alternative:

- The blend's knobs (window, decay, weights) map directly onto the ticket's "config-driven
  weights and window" requirement and are interpretable in news/UI copy ("form over last 5").
- ELO's single-number output hides the form/career split the rankings UI wants to display.
- Both passed every invariant fixture identically, so there is no evidence-based reason to
  prefer ELO's added complexity; but keep it selectable via config per the design doc.

**Required follow-up before production** (from finding 2): a sparse-boxer shrinkage rule so
few-fight boxers cannot outrank experienced ones on normalized scores alone. Suggested default:
scale the career component by `min(fights, MinFights) / MinFights`, or exclude boxers below
MinFights from v2 rankings entirely (product call).

## Tie-break rule (confirmed in harness)

Score desc → career points desc → total fights desc → boxer ID asc. Deterministic; never map
iteration. Matches existing `wins DESC` conventions in `internal/store/rankings.go`.

## Next step

Wire the winning score into `internal/store/rankings.go` as a new additive criteria, bump the
Redis cache key version, derive rank deltas, and add the integration tests from the ticket —
then MAT-212 (UI) consumes the deltas/stage data. Linear comment on MAT-201 pending MCP
reconnect.
