# ADR-0159: AIの原因分析と構成設計は、実行を開始してから結果を読む

**Date**: 2026-12-13
**Status**: accepted
**Deciders**: リポジトリ所有者（非同期化と保存先を決定）

## Context

`AnalyzeFailure`は最長2分、`DesignArchitecture`は最長3分かかる。MCPクライアントには60秒で打ち切るものがあり、エージェントからは使えない。仕様上の非同期の形（MCPのTasks拡張）は、2026-12-13時点で主要なホストが対応を掲げておらず、使っているGo SDKにも実装が見当たらない。

## Decision

1. 2つのRPCは実行を開始して`AiRun`をすぐ返す。`GetAiRun`が状態と結果を返す。同期の形は残さない
2. `AiRun`は共通の`ResourceStatus`を持ち、`wait_for_resource`で待てる
3. 実行の記録は今の`ai_runs`（出力は持たない）。**結果だけをValkeyに1時間置く**（`ai:run_result:<run_id>`、[ADR-0158](0158-ephemeral-data-goes-to-valkey-and-shared-instances-separate-each-service.md)）。保持が切れた後も状態は返し、理由を`ResultExpired`にする
4. 読めるのは開始した本人だけ。他人のRunは`NotFound`
5. 実行は`ai-admin`のプロセス内で行う。同時の実行は利用者ごとに3、プロセスで32まで。停止時は猶予の後に打ち切り、失敗として記録する。プロセスが落ちて`running`のまま残ったものは、打ち切りの時間を過ぎたら読むときに失敗（`Interrupted`）とする
6. SDKは開始して待つ形に包み、呼び出し方を変えない

## Alternatives Considered

### Alternative 1: MCPアダプタだけで非同期にする
- **Pros**: `ai`のAPIを変えない
- **Cons**: アダプタが結果と実行を持つ。CLIやConsoleの長いリクエストは残る
- **Why not**: 状態は実行するサービスが持つ方が、待ち方が他のリソースと揃う

### Alternative 2: 結果をPostgresに置く
- **Pros**: 部品が増えない
- **Cons**: 期限の削除を自分で書き、消した後もバックアップに残る
- **Why not**: 一時データはValkeyに置く（ADR-0158）

## Consequences

### Positive
- エージェントが原因分析と構成設計を使える
- 長いHTTPリクエストが無くなる

### Negative
- `ai-admin`はValkeyが要る（`AI_ADMIN_VALKEY_ADDR`）
- 呼び出し側は2回以上の呼び出しになる

### Risks
- ログ由来の内容を含みうる結果が、最長1時間Valkeyに残る。ディスクには書かない設定で、開始した本人しか読めない
- 実行中は、開始時の利用者のトークンでツールを呼ぶ。期限の近いトークンで始めると、途中のツール呼び出しが失敗する（同期の形でも同じ）
- Valkeyから追い出されると、結果が`ResultExpired`になる。LLMの費用はかかった後である
