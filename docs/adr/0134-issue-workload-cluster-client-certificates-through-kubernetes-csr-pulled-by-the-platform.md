# ADR-0134: ワークロードクラスタのmTLSクライアント証明書は、Kubernetes CSR APIで要求し、Platformが各クラスタのCSRを取りに行って署名する

**Date**: 2026-11-12
**Status**: proposed
**Deciders**: lon9

## Context

ワークロードクラスタからPlatformのworkload entryPointへの接続（iam-nodeagentのiam-authz、TraefikのOTLP、[ADR-0131](./0131-workload-clusters-export-traces-directly-to-the-platform-collector.md)）は、クラスタごとのクライアント証明書によるmTLSで認証する。Platform側は[multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md) Phase 4で、cert-managerが2つのCA（サーバー用・クライアント用）とクラスタごとのクライアント証明書（有効期間1年、期限の90日前に更新）を発行・更新するようにした。サーバー証明書の差し替えは、TraefikがKubernetes CRD provider経由でSecretを監視するため、再起動なしで反映される。

残っている手作業は次のとおり。

- クライアント証明書はPlatformで更新されても、各ワークロードクラスタへのコピーは**手動**（`deploy/cluster/cert-manager/README.md`）。コピーを忘れると、約275日後以降に期限が切れて接続できなくなる。
- 失効はCA単位でしかできない。1クラスタを外すにはクライアントCAを入れ替え、全クラスタの証明書を無効にする。
- 秘密鍵をPlatformで生成してクラスタ間で運ぶため、鍵がPlatformの外に出る。
- iam-nodeagentとTraefikのOTLP exporterは、クライアント証明書を**起動時にしか読まない**（Secretが更新されても、再起動するまで古い証明書を使い続ける）。

技術選定の基準は「使用リソースを最小化してコスパを最大化する」こと（既存方針）。Platform→ワークロードのAPI呼び出しは、ワークロードのapiserverがPlatformのissuerをOIDCで信頼する形で既に成立している（multi-cluster TODO「クラスタ間の配線」3、決定C）。

## Decision

クライアント証明書は、**ワークロード側で鍵とCSRを作り、Platformのコントローラが各クラスタのCSRを読んで署名する**。

1. ワークロードクラスタの小さなagent（CronJob）が、鍵を作り、独自の`signerName`（例: `minerva.dev/workload-client`）で `CertificateSigningRequest` を作る。agentは専用のServiceAccountで動く。
2. Platformのコントローラが、既にPlatformが持つワークロードクラスタ向けの資格情報で各クラスタのCSRを監視する。**接続は常にPlatform→ワークロードの向き**で、Platformに新しい公開口は作らない。
3. コントローラは、CSRの`spec.username`（ワークロード側のapiserverが付ける。要求者は偽造できない）が、そのクラスタのagentのServiceAccountであること、CSRのCNが`iam-nodeagent-<クラスタID>`であること、用途が`client auth`のみであることを確認する。一致しなければ拒否する。
4. 一致したら、Platformのcert-managerに`CertificateRequest`を作り、既存の`workload-client-ca`の`ClusterIssuer`で署名させる。**CA鍵にコントローラは触れない**。署名結果をCSRの`status.certificate`に書き戻す。
5. agentは証明書を受け取り、`iam/iam-nodeagent-backend-tls`と`traefik/otlp-client-tls`のSecretを更新する。サーバーCAの公開証明書も同時に更新する。
6. 証明書は**短命**にする（数日〜1週間を想定し、実装時に決める）。失効は、そのクラスタのCSRへの署名をやめること（更新の拒否）で行い、CRL/OCSPは持たない。

## 未実装（2026-12-19時点）

決定の1〜5はどれも未実装。`CertificateSigningRequest`を扱うPlatform側のコードが無い（現状の証明書は`clusters join`の手順で配る）。

- [ ] ワークロードクラスタのagent（CronJob）: 鍵とCSRの作成（独自の`signerName`）、専用ServiceAccount
- [ ] Platformのコントローラ: 各クラスタのCSRの監視（Platform→ワークロードの向き）
- [ ] CSRの検証（`spec.username`がagentのServiceAccount、CNが`iam-nodeagent-<クラスタID>`など）
- [ ] cert-managerの`CertificateRequest`による`workload-client-ca`での署名と、`status.certificate`への書き戻し
- [ ] agentによる`iam-nodeagent-backend-tls`・`otlp-client-tls`のSecret更新と、サーバーCAの同時更新
- [ ] 自動更新（クラスタ自動スケールのTODOで対象外）

## Alternatives Considered

### Alternative 1: 手動配布のまま、期限アラートだけ入れる
- **Pros**: 実装がほぼ不要。追加リソースなし。
- **Cons**: 更新は手作業のまま。失効はCA単位のまま。鍵がPlatformの外に出る。
- **Why not**: クラスタが増えると手作業が負担になる。当面の中継ぎとしては有効なので、本ADRの実装までのつなぎに入れてよい。

### Alternative 2: Platformが各クラスタのSecretへpushする
- **Pros**: 小さな実装で済む。
- **Cons**: PlatformのAPI資格情報に、ワークロードクラスタの`iam`・`traefik`のSecret書き込み権限が要る。Platformが侵害された時の被害範囲が広がる。秘密鍵がネットワークを渡る。
- **Why not**: 本案のコントローラに必要な権限は、CSRの読み取り・`status`更新・`signers`の`sign`だけで、Secretの書き込みより狭い。

### Alternative 3: ワークロード側のcert-managerからPlatformの署名サービスにCSRを送る
- **Pros**: 鍵がクラスタの外に出ない。
- **Cons**: Platformに署名用の公開エンドポイントが増え、認証・レート制限の設計が要る。各ワークロードクラスタにcert-managerが要る。
- **Why not**: 本案はKubernetesのCSR APIとワークロード側のapiserverに識別を任せられ、公開口が増えない。

### Alternative 4: step-ca + step-issuer
- **Pros**: 既製のCAとcert-manager連携がある。受動的な失効（更新の拒否）が使える。
- **Cons**: step-issuerの認証はJWK provisionerの**共有パスワード**で、各ワークロードクラスタにそれを置くことになる。1クラスタが侵害されると他クラスタ名の証明書も発行できる。K8sSA provisionerは1インスタンスに1つしか置けず、CAと同じクラスタ内で動く前提。
- **Why not**: クラスタ別の識別が守れない。

### Alternative 5: Vault PKI（Kubernetes auth / JWT auth）
- **Pros**: クラスタ別の認証とPKIを一体で扱える。
- **Cons**: Vaultという大きな依存が増える。Kubernetes authはクラスタごとにhostとtoken reviewerの設定が要る。
- **Why not**: 資源最小化の基準に反する。

## Consequences

### Positive
- クライアント証明書の更新と配布が自動になり、手動コピーの漏れによる期限切れがなくなる。
- 秘密鍵がワークロードクラスタの外に出ない。
- 認証はワークロード側のapiserverが保証し、証明書に依存しない。更新が止まっても、SAトークンはkubeletが更新するので復旧できる。
- 失効がクラスタ単位でできる（そのクラスタのCSRに署名しない）。短命の証明書は数日で失効する。
- Platformに新しい公開エンドポイントが増えない。

### Negative
- Platform側のコントローラ（新規）と、ワークロード側のagent（新規）を実装・運用する必要がある。
- ワークロードクラスタ側のRBACに、Platformのサービスアカウント（`iss`・`sub`）を主体として、CSRの読み取り・`status`更新・承認・`signers`の`sign`を許可する設定が増える。
- 証明書が短命になるため、更新が失敗し続けると接続が切れる。更新失敗のアラートが必須になる。

### Risks
- iam-nodeagentとTraefikのOTLP exporterは証明書を起動時にしか読まないため、**更新だけでは新しい証明書が使われない**。対応は本ADRの範囲外だが、短命にするほど重要になる（別ADRまたは別TODOで扱う）。候補は、iam-nodeagentのTLS設定を`GetClientCertificate`にして接続のたびに読み直すこと、TraefikのOTLP exporterはagentがDeploymentのannotationを更新してrolloutを起こすこと。
- 未確認の前提がある。Kubernetes CSR APIの`signers`の`sign`権限、承認の流れ、独自`signerName`が`expirationSeconds`をどこまで守れるかは、実装前にkindで確認する。
- 既存のkubeconfigのトークン（Platformのサービスのprojected token）の権限範囲は、本ADRを書いた時点では確認していない。コントローラ用に新しいServiceAccountを分けるかを、実装時に決める。
- コントローラをどのサービスに置くか（新規cmd、または既存Platformサービス）は未決。

## 更新（2026-11-20、DES-02。DOC-03）

呼び出し元クラスタの識別（CF-06）は、証明書のSubjectではなく、レジストリで `service_name` から引く方式に決まり、実装済み（命名規約 `<service>-<clusterID>`、`pkg/caller` の `RequireClusterOf`）。したがって本ADRの証明書は**通信路のmTLSのためだけ**にあり、呼び出し元クラスタの識別には使わない。識別に使えるかという問い（`05` 4章）は「使わない」で閉じる。発行・更新・失効の運用の未確定事項（上記のRisks）は、mTLSを実装するとき（DES-09で内部通信のTLS方針を決めた後）に確定する。Statusは `proposed` のままにする。
