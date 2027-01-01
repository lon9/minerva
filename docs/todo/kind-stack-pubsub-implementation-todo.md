# Kind スタックに PubSub Service を載せる 実装TODO

`pubsub-admin` と テナント用 NATS（`nats-tenant`）を Kind に導入し、テナントの Publish / Subscribe を通す。

- 設計の正: [pubsub-service-implementation-todo.md](./pubsub-service-implementation-todo.md)（収束ループ、ドリフト修復は Resync 再 Ensure 方式、持ち越し事項あり）。
- 現状: コア用 `nats` は導入済み。テナント用 `nats-tenant`（replicas 3、`authSecretName`、storage、tls）と `pubsub-admin` は chart のみ。
- 範囲外: NATS の本番 TLS 運用、3 レプリカの障害試験（Kind は worker 1 台）。

- 方針: 実行基盤・Database と同じ。ホスト実行の goreman（`make dev-*`）ではなく `deploy/dev/cluster/stack.sh` / `bootstrap.sh` / `stack-values/` を拡張し、`deploy/helm/` の chart を Kind（`minerva-dev`）に Helm だけで導入する。互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。
- 各 Phase の共通手順: ①`stack-values/` の values と不変条件テストを RED で書く → ②`releases.tsv` に追記（順序の正。`TestInstallOrder` 等が自動で検査する）→ ③`stack.sh up` で実機導入 → ④実機で見つかった chart の穴を RED→GREEN で直す → ⑤RUNBOOK / `deploy/README.md` を更新。
- 着手前に `kind get clusters` と `free -g` を確認し、空きメモリを各 Phase の完了時に記録する（Phase 0 の実績は空き約 7〜8GB）。メモリが逼迫したら Flagger / zot / Prometheus の保持など既存側を縮める前に、まずユーザーに確認する。

## Phase 0: 土台

- [x] 現状確認: コア `nats`（制御プレーンのイベント）とは別クラスタ。`nats-tenant-auth` と `nats-system-creds` は pubsub-admin でも bootstrap.sh でもなく `scripts/pubsub-dev-nats -production` が作る（完了済みの設定には触れない冪等動作）。stack.sh の `pre_install_nats_tenant` から実行する。NetworkPolicy は adminFrom の既定が同一 namespace の podSelector のため、別 namespace の pubsub-admin には namespaceSelector が要る
- [x] `stack-values/pubsub_test.go` を RED で追加: 導入順、NATS 接続先、Secret 名と bootstrap スクリプトのフラグの一致、Stream レプリカ数とサーバ数の一致、NetworkPolicy、Hydra 登録。平文の秘密は既存の `TestNoPlaintextSecretsInValues` が検査する

## Phase 1: 導入

- [x] `nats-tenant` を `releases.tsv` へ（replicas 1、storage 1Gi）。anti-affinity は chart に無いので対応不要
- [x] `pubsub-admin` を追加（notification / authz.fallbackAddr / audit / Hydra Secret）。`bootstrap.sh` に ServiceAccount 登録とカタログ取り込みを追加。実機で Running、`make dev-stack-bootstrap` 完了。**chart の穴**: `PUBSUB_ADMIN_NATS_REPLICAS` を渡せず、1 ノードでは Stream（既定 R3）が作れなかったため `config.natsReplicas` を RED→GREEN で追加
- [x] workload-rbac / orchestrator 側に PubSub 用の権限・設定は不要（pubsub-admin は K8s API を `pubsub` namespace の Secret にしか使わず、chart の Role がその分を持つ。Orchestrator は PubSub を知らない）

## Phase 2: 通しの実機確認

- [x] Project で `pubsub` を有効化 → Topic / Subscription 作成 → Topic・Subscription とも `ACTIVE` に収束。**実機で見つかった穴**: ①`replicas: 1` でも chart が自己ルートだけの `cluster` ブロックを出し、JetStream が経路待ちで 503（`replicas` 1 では出さないよう RED→GREEN で修正）。②`stack.sh` は「イメージが無い時だけビルド」のため 10/12 ビルドの古い pubsub-admin が使われ、`PUBSUB_ADMIN_NATS_REPLICAS` 非対応と `pubsub.message.*` 欠落のカタログを取り込んでいた（再ビルド＋`init-catalog` で解消）
- [x] CLI から Publish（sequence 1）→ peek → SUBSCRIBER credential を発行し port-forward 経由の JetStream クライアントで `hello-kind` を受信。SDK 経由の確認は未実施
- [x] ドリフト修復: `/data/js` を消して nats-tenant を再起動 → 約 3.5 分で Stream・Consumer とも再作成され、再 Publish → 受信も成功
- [x] Project 削除: 猶予を DB で 31 日前へ進めると約 30 秒で `DELETING`→Account が 3→2 に減り、他 Project の Topic は無傷
- [x] テナント分離: API は両方向とも `not found`。NATS は Project A の credential で Project B の Stream に届かない（タイムアウト）

## 完了後

- [x] `RUNBOOK.md`（PubSub Service on the kind stack）/ `helm-core-services-implementation-todo.md` 更新。`deploy/README.md` は個別サービスの記載が無いため対象外
- [x] `e2e/devcluster/pubsub_test.go` を追加（実機 GREEN、約12秒）。SDK で Project 作成→`pubsub` 有効化→Topic/Subscription→credential 発行、`kubectl port-forward` 経由で Publish→Consume と別 Project からの分離を確認。**罠**: ①CLI プロファイルは `default`(localhost:8081、goreman用)ではなく `kind`（`MINERVA_DEV_STACK_PROFILE` で上書き可）。②`EnableService` 直後は IAM 反映待ちで `FailedPrecondition`（service not enabled）になるためリトライする。Publish/Subscribe 自体は NATS クライアント直で、SDK は管理 API のみ
