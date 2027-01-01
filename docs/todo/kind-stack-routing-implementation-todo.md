# Kind スタックに Routing Service を載せる 実装TODO

`routing-admin` と `routing-controller` を Kind に導入し、カスタムドメインのうち Kind で検証できる範囲を通す。

- 設計の正: [routing-service-implementation-todo.md](./routing-service-implementation-todo.md)（Phase 0-7 実装ほぼ完了。ADR の accepted 化は判断待ち）。ADR-0080（ワイルドカード証明書）・ADR-0112（Function のカスタムドメイン）。
- 現状: Traefik・cert-manager・テナント wildcard 証明書は導入済み。`routing-controller` は `issuerName` が必須。
- 範囲外: 実 ACME（DNS-01）発行、実ドメインの DNS 委任。Kind では自己署名またはステージング相当の Issuer で代替し、その差を記録する。

- 方針: 実行基盤・Database と同じ。ホスト実行の goreman（`make dev-*`）ではなく `deploy/dev/cluster/stack.sh` / `bootstrap.sh` / `stack-values/` を拡張し、`deploy/helm/` の chart を Kind（`minerva-dev`）に Helm だけで導入する。互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。
- 各 Phase の共通手順: ①`stack-values/` の values と不変条件テストを RED で書く → ②`releases.tsv` に追記（順序の正。`TestInstallOrder` 等が自動で検査する）→ ③`stack.sh up` で実機導入 → ④実機で見つかった chart の穴を RED→GREEN で直す → ⑤RUNBOOK / `deploy/README.md` を更新。
- 着手前に `kind get clusters` と `free -g` を確認し、空きメモリを各 Phase の完了時に記録する（Phase 0 の実績は空き約 7〜8GB）。メモリが逼迫したら Flagger / zot / Prometheus の保持など既存側を縮める前に、まずユーザーに確認する。

## Phase 0: 土台

- [x] 現状確認（2026-10-30）: cert-manager の ClusterIssuer（Kind 用）の名前と種類、Traefik の entryPoint、カスタムドメインの検証方式（DNS TXT 等）を設計 doc と chart で確認
- [x] `stack-values/routing_test.go` を RED で追加: 導入順（`traefik`・`application-admin` より後）、`issuerName` が実在 Issuer と一致、Hydra Secret 名の一致、平文の秘密が無い

## Phase 1: 導入

- [x] `routing-controller` を追加（`issuerName` は Kind 用 Issuer）。RBAC は `workload-rbac` 側に定義済みかを確認
- [x] `routing-admin` を追加（`kubeClusters`、`notification`、`authz.fallbackAddr`、`audit.*`）。`bootstrap.sh` に Hydra クライアント登録
- [x] Traefik のルートに `routing-admin` を追加（ポート明示に注意）

## Phase 2: 通しの実機確認

- [x] CLI でカスタムドメインを登録 → 検証待ち → 検証（Kind では検証ステップを疑似化する手段を決める）→ Ready
- [x] 証明書が Issuer から発行され、Traefik が `Host` ヘッダでルーティングする（`curl --resolve`）
- [x] ドメイン削除で IngressRoute / Certificate / TLS Secret が後始末される（Project 削除経由も実機確認済み、下記）
- [x] 他 Project の Application に同じドメインを登録できない（重複・奪取の拒否）
- [x] Function のカスタムドメイン（ADR-0112）: `e2e/devcluster/function_custom_domain_kind_test.go` で確認（2026-10-30、PASS 約250秒。Function を Ready まで build → `--function` 相当で登録 → TXT 公開 → ACTIVE → Traefik 443 に SNI/Host を付けて TLS で 200）。Pebble 証明書のため検証はスキップ

## 完了後

- [x] `e2e/devcluster/custom_domain_kind_test.go` を追加（2026-10-30、PASS 約75秒、下記）。[x] `RUNBOOK.md` / `helm-core-services-implementation-todo.md` 更新済み（`deploy/README.md` は routing 固有の記載なし）。実 ACME が確認できていない旨を routing TODO の未検証に残す

## 実施記録（2026-10-30）

- 検証の疑似化: ADR-0104 の TXT と到達先は **dev-dns**（`routing.sh`、ClusterIP 10.96.0.53 固定）に `routing.sh dns-txt <host> <token>` で公開する。到達先は CNAME ではなく Traefik への `A`（`routing-probe.<APPS_DOMAIN>` も同じ IP）。証明書は Pebble の HTTP-01（実 Let's Encrypt ではない）。登録から ACTIVE まで約 1.5 分（dev-dns の reload と検証間隔 5s）。
- 見つかった穴（修正済み）: ①`workload-rbac` の routing SA/Binding が `paas-system` 固定 → `routingNamespace` 追加（RED→GREEN）。手適用の旧 ClusterRole は `stack.sh` の `pre_install_workload_rbac` が除去。②Traefik の `routing-admin` backend がポート無し（Service は 8111）→ `:8111`。③`OnProjectServiceEnabled` が何も付与せず `GetProject` が PermissionDenied → `project.project.reader` を新設し自己付与（ADR-0098 パターン、`ROUTING_ADMIN_IAM_PLATFORM_ADMIN_ADDR` 追加）。既存 Project は disable→enable で再付与（再同期は見送り方針）。
- Project 削除経由の後始末（2026-10-30）: 中断した e2e が残した使い捨て Project（PROVISIONING のドメイン1件、CRD あり）を `minerva project delete` で削除して確認。猶予 30 日（`DeletionGracePeriod` 定数、設定不可）のため `DELETE_REQUESTED` のまま動かず、Kind の project DB で `delete_requested_at` を 31 日前に書き換えて期限切れにした。直後に `DELETING` へ進み、約 10 秒で `OnProjectDeleted` → `PurgeProject` により custom_domains 行が `RELEASED`（論理削除、ホスト名解放）、CustomDomain CRD が消え、Environment の Namespace は約 40 秒後、Project は約 1.5 分で `DELETED`。ルート公開済みのドメインは `TestFunctionCustomDomainOnKindStack_ProjectDeletionReleasesTheServedDomain`（約 3 分、PASS）で確認: ACTIVE の Function ドメインについて CustomDomain / IngressRoute / Certificate / `cd-<id>-tls` Secret の存在を確かめ、Project 削除と猶予の期限切れ（テストが project DB の `delete_requested_at` を `e2e-%` の Project に限って書き換える）の後、4 つとも消えることを検証する。限界: これらは Environment の Namespace 内にあるため、Namespace の削除でも消える。`PurgeProject` 単独の効果とは区別できず、DB 行の RELEASED も検査していない。罠: e2e が途中で落ちると Project が ACTIVE のまま孤児になる（`e2e-pubsub-*`）。
- 未検証: 実 ACME、メモリ（導入後も空き約 7GB）。
- e2e: `TestCustomDomainOnKindStack_VerifiedHostnameIsRealizedAndReleasedOnDelete`。SDK で Project→Environment→Application（未デプロイ）→CustomDomain 登録→`routing.sh dns-txt`→PROVISIONING（`last_check` の TXT/A OK）→削除で一覧から消える、までを Gateway 経由で確認。**ACTIVE は対象外**: Release の無い Application はルートを公開せず、controller が `RouteReady=TargetNotReady` で待つ（ACTIVE と HTTPS 配信はデプロイ済み Application が要り、手動確認と Pebble 系の `custom_domain_test.go` が担当）。重複クレームは `dns-txt` が1ホスト1TXTのため再現できず（奪取は Pebble 系が担当）。
- 補足: 検証用に Application を応答させると HTTP 500 だった（デフォルトホストも同じで、ポッドにはリクエストが届く。アプリ側の挙動で routing とは無関係）。
