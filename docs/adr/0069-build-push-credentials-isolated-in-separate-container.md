# ADR-0069: Build実行はビルドコンテナとpushコンテナを分離し、レジストリ資格情報をテナントコードから隔離する

**Date**: 2026-09-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md) 10章・[ADR-0062](0062-self-hosted-container-registry-zot-on-storage-service.md) Risksで指摘した通り、Kanikoは`RUN`命令（テナントのソースコードが実行する任意コマンド）とレジストリへのpushを同一コンテナ・同一プロセスで行う。そのため、ビルド実行Podに渡したpush資格情報は、テナントが完全に制御する`RUN`コマンドから（環境変数・マウントされたファイル経由で）読み取り可能になる。

資格情報のスコープを「当該Buildのリポジトリにだけ書ける短命なもの」に絞ったとしても、有効期限内であればテナントのコードが資格情報自体を外部に持ち出して再利用できてしまう。スコープの限定だけでは、資格情報が読み取られること自体を防げない。

## Decision

**Build実行Podをマルチコンテナ構成にし、ビルド（Kaniko/Buildpacks）とpushを別コンテナに分離する。push資格情報はpushコンテナにのみマウントし、ビルドコンテナには一切渡さない。**

1. **ビルドコンテナ**: Kaniko/Buildpacksを実行し、レジストリへのpushは行わない（Kanikoの`--no-push`相当のオプション、またはBuildpacksの`--daemon`を使わない設定）。生成したOCIイメージ（tarball形式）は、Pod内の共有ボリューム（`emptyDir`）へ出力する。レジストリ資格情報は一切マウントしない
2. **pushコンテナ**: ビルドコンテナの完了後に起動し、当該Buildのリポジトリ（`<application-id>`配下）にのみ書ける短命なpush資格情報をマウントする。共有ボリュームからtarballを読み取り、レジストリへpushするだけの単機能コンテナとする
3. 2つのコンテナの順序制御は、K8sのSidecarコンテナ機能（`restartPolicy: Always`のinitContainer、またはPodの通常コンテナ間の完了待ち）で実現する。詳細な実装方式（initContainerでビルド→mainコンテナでpush、等）は実装時に決定する
4. 共有ボリュームはビルドコンテナから書き込み、pushコンテナからは可能な限り読み取り専用でマウントする

## Alternatives Considered

### Alternative 1: 単一コンテナのまま、push資格情報のスコープ（短命・当該リポジトリ限定）だけを最小化する
- **Pros**: Pod定義がシンプルなまま、実装コストが小さい
- **Cons**: スコープを絞っても、ビルドが実行されている間はテナントの`RUN`コマンドから資格情報ファイル自体を読み取れる。読み取られた資格情報は有効期限内であれば別の場所から悪用可能で、コンテナ分離ほどの隔離にはならない
- **Why not**: 「テナントコードが資格情報に到達する経路自体をなくす」という、より強い保証を優先する

### Alternative 2: `build-controller`自身がPodの外でpushを行う（Podはビルドのみ）
- **Pros**: push資格情報をPod（テナント実行環境）に一切渡さずに済む
- **Cons**: `build-controller`という2章で「gRPC CRUD層とジョブ実行/reconcileという性質の異なる処理を分ける」ために独立させたコントローラプロセスに、イメージ層全体の転送という重い処理を持ち込むことになる。`build-controller`のメモリ/ディスクを一時的に大きなイメージが経由し、複数Buildの同時実行時のスケーラビリティに劣る
- **Why not**: コンテナ分離（採用案）で同等のセキュリティ境界を得られる上、`build-controller`をreconcile専用の軽量プロセスに保てる

## Consequences

### Positive
- テナントが完全に制御する`RUN`コマンド実行環境（ビルドコンテナ）から、push資格情報への到達経路が物理的になくなる（別コンテナ＝別プロセス空間・別ファイルシステム）
- `build-controller`はreconcile専用のまま保たれ、2章の設計方針と整合する

### Negative
- Pod定義・コンテナ間のイメージ受け渡し（共有ボリューム）の実装が増える
- ビルド失敗時のログ収集・トラブルシューティングがコンテナ単位に分かれる

### Risks
- 共有ボリュームの権限設定を誤ると、pushコンテナ側からビルドコンテナのファイルシステム全体（テナントのソースコードを含む）が見えてしまう可能性がある。読み取り専用マウント等での緩和を実装時のTDD対象とする

## Related

- [ADR-0062](0062-self-hosted-container-registry-zot-on-storage-service.md): 本ADRが解決するRisksの出所
