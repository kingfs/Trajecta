#!/usr/bin/env bash
# Exhaustive model checking for the state machines documented in
# docs/STATE_MACHINES.md. Downloads nothing: put tla2tools.jar in
# formal/tla2tools.jar (or set TLA_JAR).
set -uo pipefail
cd "$(dirname "$0")/.."
JAR="${TLA_JAR:-.tla/tla2tools.jar}"
if [ ! -f "$JAR" ]; then
  echo "missing TLA+ tools: put tla2tools.jar at $JAR or set TLA_JAR" >&2
  exit 2
fi
mkdir -p formal/out
# TLC leaves trace-exploration modules next to the spec when it finds a
# counterexample; the logs in formal/out are the artefact we keep.
rm -f formal/tla/*_TTrace_*
WORKERS="${WORKERS:-2}"
failed=0

run_tlc() {
  local spec="$1" cfg="$2"
  java -XX:+UseParallelGC -cp "$JAR" tlc2.TLC -config "formal/tla/$cfg.cfg" \
    -workers "$WORKERS" -cleanup "formal/tla/$spec.tla" > "formal/out/$cfg.log" 2>&1
  echo $?
}

expect_violation() {
  local spec="$1" cfg="$2" invariant="$3" code
  code=$(run_tlc "$spec" "$cfg")
  if grep -q "Invariant $invariant is violated" "formal/out/$cfg.log"; then
    echo "ok   $cfg: $invariant found"
  else
    echo "FAIL $cfg: expected a violation of $invariant (tlc exit $code)"
    failed=1
  fi
}

expect_property_violation() {
  local spec="$1" cfg="$2" property="$3" code
  code=$(run_tlc "$spec" "$cfg")
  if grep -q "Temporal property $property was violated" "formal/out/$cfg.log"; then
    echo "ok   $cfg: property $property found"
  else
    echo "FAIL $cfg: expected a violation of property $property (tlc exit $code)"
    failed=1
  fi
}

expect_pass() {
  local spec="$1" cfg="$2" code
  code=$(run_tlc "$spec" "$cfg")
  if [ "$code" -eq 0 ] && ! grep -q 'Error: Invariant' "formal/out/$cfg.log"; then
    echo "ok   $cfg: all invariants hold"
  else
    echo "FAIL $cfg: model checking did not complete cleanly (tlc exit $code)"
    failed=1
  fi
}

echo "RouterHealth: the audited admission/health machine..."
expect_violation RouterHealth RouterHealth.channel.admission ChannelProbationAdmission
expect_violation RouterHealth RouterHealth.channel.probation-failure ProbationFailureNotHealthy
expect_violation RouterHealth RouterHealth.model.buggy ModelProbationAdmission
expect_pass      RouterHealth RouterHealth.channel.fixed
expect_pass      RouterHealth RouterHealth.model.fixed

echo "JobQueue: the parse/analysis job machine..."
expect_violation JobQueue JobQueue.buggy AtMostOneExecutor
expect_violation JobQueue JobQueue.buggy.status StatusInVocabulary
expect_violation JobQueue JobQueue.buggy.completion CompletionFromCurrentClaim
expect_pass      JobQueue JobQueue.fixed
expect_pass      JobQueue JobQueue.fixed-noleak

echo "KeyRotation: the crash window around the local secret..."
expect_violation KeyRotation KeyRotation.buggy EveryRowDecryptable
expect_pass      KeyRotation KeyRotation.fixed

echo "PluginConfig: two concurrent PATCHes for different plugins..."
expect_violation PluginConfig PluginConfig.buggy BothApplied
expect_pass      PluginConfig PluginConfig.fixed

echo "OutputIndices: items announced before reasoning arrives..."
expect_violation OutputIndices OutputIndices.buggy IndicesUnique
expect_violation OutputIndices OutputIndices.buggy.stability IndexStable
expect_pass      OutputIndices OutputIndices.fixed

echo "LocalRetry: the local Responses retry loop..."
expect_property_violation LocalRetry LocalRetry.buggy EventuallySuccess
expect_pass               LocalRetry LocalRetry.fixed

if [ "$failed" -ne 0 ]; then
  echo "state-machine verification failed" >&2
  exit 1
fi
rm -f formal/tla/*_TTrace_*
echo "all state-machine models behaved as documented"
