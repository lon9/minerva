# ADR-0188: agent-orchestratorは、自分で見つけた欠陥を印なしで直し始める

**Date**: 2026-12-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0187](0187-agent-orchestrator-polls-github-for-labeled-issues.md)は、書き込み権限のある人の印が付いたissueだけを始めると決めた。人の関与をさらに減らすには、人が課題を書かなくても仕事が始まる必要がある。当初は人の書いた目標ファイルから課題を作る案だったが、目標ファイルはすべてのリポジトリにあるわけではない。

## Decision

設定ファイルに`planning`を書いたリポジトリでは、計画役がコードから欠陥を探し、**印もissueも無しに**直し始める。直したPRは自動マージしない。詳しくは[設計書](../design/agent-orchestrator-design.md)の11.12。

## Alternatives Considered

### Alternative 1: issueを作り、人が印を付けたら始める
- **Pros**: 始める前に人が選べる。
- **Cons**: 人がissueを読む手間が増える。直していない脆弱性が公開される。
- **Why not**: 人の判断はPRを読む時に一度だけにする。

### Alternative 2: 人の書いた目標ファイルから作る
- **Pros**: 方向を人が決められる。新しい機能も出せる。
- **Cons**: 目標ファイルが無いリポジトリでは何も起きない。
- **Why not**: 必要になれば後から足せる。

## Consequences

### Positive
- 何も書かなくても、欠陥を直すPRが来る。
- issueの権限と、二重作成の対策が要らない。

### Negative
- 人が始める前に選べない。要らない修正にも費用がかかる。
- 直せなかった案は、`GET /works`でしか見えない。

### Risks
- 費用が増え続ける。1日の上限、残っている仕事の上限、閉じられた割合での停止で抑える。
- 意図した動作を欠陥とみなす。自動マージしないことと、閉じた案を繰り返さないことで守る。
- 公開リポジトリでは、脆弱性を直すPRが、直る前の欠陥を示す。READMEに書く。
