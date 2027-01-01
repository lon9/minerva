# ADR-0131: ワークロードクラスタのTraefikのトレースは、Platformのcollectorへ直接OTLPで送る

**Date**: 2026-11-08
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0097](./0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)でワークロードクラスタを複数持つ構成にした。現状のトレース基盤（[ADR-0039](./0039-otel-collector-central-deployment-not-daemonset.md)の中央otel-collector、[ADR-0040](./0040-jaeger-as-self-hosted-trace-backend.md)のJaeger）はPlatform（Kindでは兼用クラスタ）にだけあり、`releases-workload.tsv`にも含まれない。

- ワークロードクラスタのTraefik（テナントのアプリへの入口）は、共有のdev値だと宛先がクラスタ内DNSの`otel-collector.monitoring.svc.cluster.local:4317`で、ワークロードクラスタからは届かない。
- 同じ「ワークロードクラスタ → Platform」の送信（Hydra、iam-authz、S3、zot、tenant NATS）は、いずれもTraefikのworkload entryPoint等で公開する型が決まっている（[cluster-topology-design.md](../architecture/cluster-topology-design.md) 3.1、multi-cluster TODO Phase 4）。トレースにはこの経路が無い。
- ワークロード側のcontroller（orchestrator、build-controller、routing-controller）は、**スパンを作る処理を持たない**。reconcileにも、Platformを呼ぶConnectクライアントにも、`tracer.Start`もinterceptorも無い（`otelconnect`を付けているのはbuild-adminなどPlatform側のサーバーだけ）。実機でも、送信設定を入れたcontrollerからJaegerに出るスパンは無かった。加えて、controllerはPlatformのadminが書いたCRDを非同期に処理するため、ユーザーのリクエストと親子でつながるトレースにはならない。運用者がcontrollerの詰まりを知りたいなら、トレースよりcontroller-runtime標準のメトリクスとログが向く。
- テナントのワークロードの分散トレースは[workload-observability-design.md](../design/workload-observability-design.md)でスコープ外。
- 技術選定の基準は「使用リソースを最小化してコスパを最大化する」こと。

したがって本ADRの対象は、ワークロードクラスタの**Traefik**に限る。

## Decision

ワークロードクラスタにはcollectorもJaegerも置かない。ワークロード側のTraefikは、Platformの中央otel-collectorへOTLP/gRPCで**直接**送る。

Platform側は、workload entryPointにOTLP/gRPCの口を足して公開する。iam-authzのmTLS gRPCルート（`workload-iam-authz`）と同じ型にする。

- **認証**: クラスタごとのクライアント証明書によるmTLS（TLS 1.3）。OTLPエクスポータのBearerトークンは期限更新が面倒なため使わない。証明書の発行・失効は、iam-authzのクライアント証明書（`workload-mtls.sh`、本番はcert-manager等）と同じ運用に載せる。
- **公開する範囲**: `TraceService`のパスのみ。メトリクス・ログのRPCは出さない。
- **送信元の識別**: Traefikのリソース属性（`tracing.resourceAttributes`）でクラスタID（`minerva.cluster.id`）を付ける。
- **保護**: 送信元IP単位のレート制限をworkload entryPointでかける。
- **宛先**: ワークロード用のstack-values（`stack-values/clusters/<id>/traefik.yaml`）で、Platformの公開名（`otlp.minerva.example`）に切り替える。

Platform側の構成（ADR-0039の中央Deployment、ADR-0040のJaeger）は変えない。

## Alternatives Considered

### Alternative 1: ワークロードクラスタごとにcollectorを置き、Platformのcollectorへ転送する
- **Pros**: 送信失敗時のバッファ、バッチ処理、属性付与を各クラスタ内で完結できる。Platformへの公開口は、collectorからの1本に絞れる。
- **Cons**: クラスタ数ぶんcollectorのPodが増える。
- **Why not**: tail-basedサンプリングは採用しない（observability-design.md）ため、collectorを挟む主な利点が効かない。トレースは欠けても致命的でなく、バッファの価値も小さい。送信元はクラスタあたりTraefik1つで、直接送る設定の数も少ない。リソース最小化の基準に反する。

### Alternative 2: ワークロード側はトレースを送らない（現状維持）
- **Pros**: 追加の公開口も運用も要らない。
- **Cons**: ワークロード側の入口（Traefik）のリクエストが、クラスタ境界で追えなくなる。共有値の`otlpEndpoint`には届かない宛先が残る。
- **Why not**: Traefikはテナントのアプリへの入口で、運用者が追いたい対象である。

### Alternative 3: ワークロードクラスタごとにJaegerとcollectorを置く
- **Pros**: クラスタ内で完結し、Platformとの通信が要らない。
- **Cons**: トレースがクラスタごとに分かれ、1リクエストを1本で追うという目標が成立しない。Jaegerはクラスタ数ぶん増える。
- **Why not**: 目標に反し、リソースも最も多く使う。

### Alternative 4: controllerにもスパンを足して同じ経路で送る
- **Pros**: controllerの挙動を、トレースで見られる。
- **Cons**: reconcileに`tracer.Start`を足し、CRD経由の`traceparent`伝播（span link）まで入れると、admin・CRD・controllerの3か所を変える。reconcileは非同期で、親子のトレースにならない。
- **Why not**: 知りたいのは「詰まり・失敗」で、controller-runtime標準のメトリクスとログで足りる可能性が高い。必要性が見えてから別ADRで判断する。

## Consequences

### Positive
- ワークロードクラスタに追加のPodが増えない。
- Platformから見たトレースの宛先が1つのまま保たれる。
- 既存の「workload entryPointでハブへ」の型と、mTLS・レート制限の仕組みをそのまま使える。
- 実機（kind 2クラスタ）で、wl2のTraefikのスパンが`minerva.cluster.id=wl2`付きでJaegerに出ることを確認した。

### Negative
- Platformが停止または到達不能な間、ワークロード側のスパンはSDKのメモリ内バッファの範囲で落ちる。トレースは欠けても致命的でないため許容する。
- workload entryPointに、公開する口が1つ増える。
- ワークロード側controllerの挙動はトレースでは追えない。

### Risks
- スパン量が増えてworkload entryPointの口が詰まる場合は、Alternative 1（クラスタごとのcollector）へ切り替える。
- 外部のOTLPクライアントがTraceService以外のRPCを送っても、Traefikのパス限定で拒否される。この拒否は単体では未検証。
