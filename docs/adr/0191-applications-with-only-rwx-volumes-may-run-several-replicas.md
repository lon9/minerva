# ADR-0191: ReadWriteManyのVolumeだけをマウントするApplicationは、複数のレプリカで動かせる

**Date**: 2026-12-31
**Status**: accepted
**Deciders**: minervaの開発者（2026-12-31に承認）

## Context

[ADR-0176](0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)は、VolumeをマウントするApplicationのレプリカを1に固定した。当時の対象はReadWriteOnce（持ち主は1つ）だった。ReadWriteMany（RWX）のVolumeは複数のPodから同時に書ける（[スパイク](../spikes/volume-rwx-spike-results.md)は複数のWorkspaceで確認）のに、この制限のためにApplicationを水平に増やせない。agent-orchestrator（[ADR-0190](0190-agent-orchestrator-may-run-several-works-at-once.md)の第2段階）がこれを必要とする。

## Decision

**マウントするVolumeがすべてRWXのApplicationは、レプリカ数の制限を受けない。** RWOを1つでも含むApplicationは、これまでどおりレプリカ1とする。ADR-0176の「Volumeを使うApplicationは複数レプリカが使えない」を、この点だけ変える。

- **判定に使う値:** CRDの検査規則とDeploymentの組み立てはApplicationしか見ない。application serviceが、マウントの検査（Volumeを読む）の時に、アクセスモードをApplicationのマウント情報に写す。利用者は指定できない。Volumeの`accessMode`は作成後に変えられないので、写した値は古くならない。値が無いマウントはRWOとして扱う。
- **デプロイ:** Volumeを持つApplicationは、RWXでも`Recreate`のままとする。
- **カナリア:** Volumeを持つApplicationでは、これまでどおり使えない。
- **Job:** 変えない。

## Alternatives Considered

### Alternative 1: RWXではローリングアップデートにする
- **Pros**: 版の入れ替えで停止しない。
- **Cons**: 新旧の版が、同じVolumeを同時に読み書きする。今までVolume付きのApplicationは、これが起こらないことを前提にできた。
- **Why not**: 利用者のアプリが新旧の共存に対応しているかは、プラットフォームには分からない。必要になれば、利用者が選べる設定として足す。

### Alternative 2: レプリカ数の制限をすべて外し、RWOはPodの起動の失敗に任せる
- **Pros**: 実装が少ない。
- **Cons**: 2つ目のPodが`Pending`のまま残り、原因が分かりにくい。
- **Why not**: 作成の時に断る方が分かりやすい。

### Alternative 3: orchestratorとCRDの検査が、Volumeを読んで判定する
- **Pros**: Applicationに値を写さない。
- **Cons**: CRDの検査規則（CEL）は、別のリソースを読めない。
- **Why not**: 検査規則が使えなくなる。

## Consequences

### Positive
- RWXのVolumeを共有するApplicationを、水平に増やせる。

### Negative
- 版の入れ替えの間は、全レプリカが止まる。
- マウント情報に、Volumeから写した値が1つ増える。

### Risks
- **同時の書き込み:** NFSでは`flock`が効かない。アプリは、ファイルのロックに頼らずに書き込みを調整する必要がある。ドキュメントに書く。
- **性能:** メタデータの多い作業は遅い（ADR-0176の実測）。レプリカを増やしても変わらない。
