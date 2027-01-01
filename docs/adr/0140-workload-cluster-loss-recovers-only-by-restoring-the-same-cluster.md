# ADR-0140: ワークロードクラスタの喪失からの復旧は、同じクラスタをetcdスナップショットから戻す方法に限り、別クラスタへの移設は当面設計しない

**Date**: 2026-11-20
**Status**: accepted
**Deciders**: lon9

> DES-13（CF-20）。「設計する／当面しない」のうち、ユーザーが「当面しない」を選んだ。

## Context

ワークロードクラスタを丸ごと失う（etcdもノードも戻らない）と、そのクラスタ上のProjectのCRD、config Secret、CNPGのCluster定義が失われる。別クラスタへProjectを移す手順・RPC、Databaseの台帳をPlatform側へ持つ設計は無い。一方、etcdの定期スナップショットと復元手順は ADR-0137（OPS-02）と `docs/guides/RUNBOOK.md` にある。minervaは初回リリース前で、運用規模は小さい。

## Decision

1. **復旧は、同じクラスタ（または同じ名前・同じ構成で作り直したクラスタ）へetcdスナップショットを戻す方法に限る。** 手順は RUNBOOK の「etcd snapshot, backup and restore」と「When a workload cluster fails」。復旧前にそのクラスタを `DRAINING` にして新規の配置を止める。
2. **Projectの別クラスタへの移設、Databaseの台帳のPlatform側への退避、別クラスタでのPITR復元は、初回リリースまでは設計・実装しない。** 必要になった時点で新しいADRで決める。
3. テナントDBのバックアップはObjectStore（クラスタ外へ複製、ADR-0137）に残るので、将来の移設を妨げない。

## Alternatives Considered

### Alternative 1: Databaseの台帳だけ先にバックアップへ残す
- **Pros**: 別クラスタでのDB復元の足掛かりになる。
- **Cons**: 使い道（移設手順）が無いまま、保守するものが増える。
- **Why not**: YAGNI。移設を設計するときに一緒に決める。

### Alternative 2: Project移設まで設計する
- **Pros**: クラスタ喪失の最悪ケースに備えられる。
- **Cons**: 規模が大きく、配置・Quota・Routing・Workload Identityの全てに及ぶ。
- **Why not**: 初回リリース前の優先度に見合わない。

## Consequences

### Positive
- 当面の復旧がRUNBOOKの1経路に絞られ、TST-04の訓練対象が明確。

### Negative
- etcdのスナップショットも失う（保存先も同時に失う）規模の障害では、そのクラスタのProjectは復旧できない。スナップショットのクラスタ外保存（ADR-0137）がその前提。
