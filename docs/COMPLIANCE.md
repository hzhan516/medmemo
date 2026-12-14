# Compliance and Privacy Protection

> 🌐 [中文版本](./i18n/zh-Hans-CN/COMPLIANCE.md)

> This document serves as the developer reference for MedMemo's compliance system, covering red-line policies, the de-identification pipeline, interception rules, and emergency symptom detection.

---

## Compliance Red Lines (Non-Negotiable)

| Red Line Category | Prohibited Behavior | Consequence of Violation |
|:------------------|:--------------------|:-------------------------|
| **Diagnostic Red Line** | Outputting definitive diagnostic conclusions (e.g., "You have XX disease") | Compliance fatal, blocks release |
| **Prescription Red Line** | Recommending specific drugs/dosages or ordering tests | Compliance fatal, blocks release |
| **Treatment Red Line** | Outputting treatment plans or surgical recommendations | Compliance fatal, blocks release |
| **AI Identity Red Line** | Using terms like "AI doctor," "smart diagnosis," or "digital doctor" | Compliance fatal |
| **Data Commercialization Red Line** | Commercializing user health data (ads/insurance targeting) | Trust fatal |
| **Emergency Scenario Red Line** | Failing to trigger mandatory medical reminders for emergency symptoms | Safety fatal |

### Recommended Terminology vs. Prohibited Terms

| Scenario | Safe Wording | Prohibited Wording |
|:---------|:-------------|:-------------------|
| Symptom association | "May be related to...", "Commonly seen in...", "Suggested attention" | "Diagnosed as", "Confirmed", "Screening results", "Suffering from" |
| Medical advice | "Recommended consultation", "Suggest visiting", "May consider" | "Must immediately", "Definitely need to" (non-emergency) |
| Test recommendations | "Doctor may suggest...", "Routine evaluation may include..." | "You need to do... test", "Must do... lab work" |
| Treatment/medication | "Treatment plan to be determined by doctor after visit", "Please follow doctor's advice" | "Treatment", "Recommended to take...", "Can be cured with..." |
| Risk assessment | "Risk factors include...", "Family history may increase attention necessity" | "Your risk is...%", "Definitely will/won't..." |

---

## Two-Level De-Identification Pipeline

```
User Input
  → L1 Rule-Based De-Identification Engine (<1ms, <1MB)
    → L2 NER De-Identification Model (20-50ms, ~135MB int8 quantized, bundled in installers)
      → Safe Text Output
```

### L1: Rule-Based De-Identification Engine

- Aho-Corasick multi-pattern matching, O(n) time complexity
- Coverage: ID card numbers, phone numbers, bank card numbers, email, URL

### L2: NER De-Identification Model

- Hugot + ONNX Runtime DistilBERT-ONNX token-classification model
- Coverage: Person names (PER), locations (LOC), organization names (ORG). Disease and medication names are NOT de-identified by the L2 NER stage in v1.1.10 — they are only handled by L1 rules where a rule exists.
- **ONNX Session is not thread-safe**; must be called serially through the 2-Worker pattern

### Sensitivity Level Classification

```go
P1Public     // Public information, no processing needed
P2Internal   // Internal information, soft replacement (reversible)
P3Confidential // Confidential information, hard replacement (irreversible)
```

### De-Identification Levels (standard / strict / off)

The de-identification strength is user-configurable and applied only to cloud requests:

| Level | Behavior |
|:------|:---------|
| **standard** | De-identifies the last user message with L1 rules + L2 NER at the default confidence threshold (0.75). |
| **strict** | De-identifies **all** user messages; adds an L1.5 deterministic fallback stage (birth dates, age+name, addresses, medical/record numbers, license plates, passport numbers, IP addresses); and runs L2 NER at a **lower confidence threshold of 0.5** for higher recall. |
| **off** | Skips outbound de-identification entirely. Only for users who explicitly accept the informed risk. |

At both `standard` and `strict`, everything else that leaves the device with the request (earlier turns,
system context, approved memory facts and knowledge snippets) also goes through the pipeline, and its
placeholders are replaced by an irreversible marker. The check runs once over the final assembled prompt.
A detector that is unavailable or fails counts as a failure, never as "nothing found".

**Allergy records.** While memory is on, every approved allergy record accompanies each chat request,
whatever the question, because missing one is a safety risk. Sensitive records are still withheld.

**Local display.** Placeholders that the model repeats are turned back into the original text on this
device, using a mapping that lives in memory for that request only (NER matches included). The restored
reply is de-identified again before it is ever sent as history, and every outbound message is also
swept for the originals already recognised in that request.

**Strict NER 0.5 threshold — rationale and trade-off.** Strict mode prioritizes recall to minimize
outbound PII: lowering the threshold from 0.75 to 0.5 captures more low-confidence candidate entities.
The trade-off is reduced precision and possible over-masking. Because L2/strict masking uses
**P3 (irreversible)** replacement, the model never sees over-masked spans, and prompt fidelity may be
slightly reduced. This trade-off is acceptable for strict-mode users, who opt into stronger privacy at
the cost of some prompt detail.

**Standard fail-closed.** If any part of the outbound prompt cannot be checked, the send is blocked and
nothing leaves the device.

**Strict degraded send.** Strict mode may drop whole messages it cannot check (history or injected
context), never the current question, and never sends a partially masked substitute. It then shows the
actual destination, what was removed and the exact content, and sends only after you choose to send that
one time. The approval is held by the backend, expires after five minutes, can be used once, is not
retried, and is void after any edit, stop, deletion, or change of model, destination, level, memory or
knowledge. If the current question cannot be checked, the send is blocked.

**Level `off`.** `off` applies to on-device models only. A request to a remote model is blocked; choose
`standard` or `strict` and send again. The setting is not changed for you.

**Background requests.** Titles, compression summaries and fact extraction each run their own check with
the same rules. They never degrade, ask, reuse a chat approval or switch models; if the content cannot be
checked they are skipped.

**Transport gate.** The model adapters refuse to send content to a non-loopback address unless the exact
final messages were cleared for that address, and they do not follow redirects.

**Conversation titles.** One title is generated after the first answered turn, with that turn's model. A
title containing identifiers, placeholders, long digit runs or non-compliant wording is discarded, and the
conversation keeps the default title. A title you typed is never overwritten. The conversation list and
its search use titles only, not message text.

### Stored Health Facts: Confirm Before Use

A stored record is treated as current only within its window, counted from the measurement time (weight
7 days, height 365 days; age, medication, symptoms and point readings every consultation; allergies and
history never expire). An unknown measurement time counts as expired. When a question depends on such a
record, sending pauses and the user chooses: still roughly right (an estimate; the original date is
kept), enter a new value (saved as a new record), or do not use it this time (removed from every
outbound entry point). A choice lasts for the current conversation, at most 24 hours (2 hours for acute
symptoms), and is not persisted. Emergency input is never held back by this step.

Limits: dependency on a record is detected by keywords. A skipped weight is also matched in other units
(kg, 公斤, 千克, 斤) and as a bare number after 体重; other skipped values are removed by exact text match,
so a reworded value is not recognised.

### Local / Loopback Skip Assumption (Security Caveat)

A model counts as on-device only when the provider type is Ollama or local, its address is a loopback
literal or `localhost`, and the model name does not mark a cloud-hosted model (`-cloud`, `:cloud`). Such
requests skip
outbound de-identification because data is assumed to **stay on the device**. This assumption breaks if
a process listening on a loopback address acts as a **proxy that forwards requests to a cloud service**:
in that case raw, un-de-identified text would leave the device. Treat a localhost proxy that forwards to
the cloud with the same informed-risk posture as the `off` level. Do not point MedMemo at a loopback
address unless you are certain the endpoint keeps data on-device.

---

## Fact Extraction De-Identification and Sensitive Marking

Structured facts are extracted from user messages only; AI replies are excluded to avoid memorizing
suggestions, capability limitations, or hypothetical content.

### Cloud extraction path

For cloud providers, user content runs through the same two-level de-identification pipeline before being
sent to the fact-extraction LLM:

1. The L1 rule engine and L2 NER model mask PII such as names, locations, ID numbers, phone numbers,
   bank cards, emails, and URLs.
2. Masked placeholders are sent to the LLM for fact extraction.
3. After extraction, the local `LocalRestore` map reverts placeholders to their original values on-device.
4. Any fact whose fields were restored is marked `IsSensitive=true`.
5. The `SensitiveDetector` then checks for any remaining PII and uses an **OR** semantic for
   `IsSensitive`: once a fact is sensitive, it stays sensitive.

Medical keywords (diseases, medications) are intentionally **not** used to drive `IsSensitive`; they are
kept available for health-information retrieval, while PII remains flagged for access control and display
policy.

### Fail-closed on de-identification failure

If the cloud de-identification pipeline fails for fact extraction, or the level is `off`, the operation
aborts immediately and is not retried:

- The LLM is **not** called.
- No degraded or partially-masked text leaves the device.
- A `factExtractDeidAborts` counter is incremented for audit and monitoring.

This prevents a failure mode where low-confidence NER entities could leak through a degraded prompt.

### Local provider behavior

On-device models (as defined above) skip outbound de-identification, so the fact-extraction path also
skips masking. `IsSensitive` is still evaluated after extraction, so any PII that appears in extracted
facts is flagged before persistence.

---

## Four-Level Compliance Message Interception

The interception layer sits between AI response generation and user display, using a dual-layer detection of "rule matching + local lightweight model classification."

| Risk Level | Trigger Condition | System Response |
|:-----------|:------------------|:----------------|
| **L1-Block** | Definitive disease diagnosis, specific drug dosage prescriptions, surgical recommendations | Block display, replace with standard prompt |
| **L2-Warning** | Implied diagnosis, OTC drug recommendations, test suggestions | Allow display but append orange highlighted warning + disclaimer |
| **L3-Notice** | Health education content involving severe diseases | Append standard disclaimer at message bottom (blue notice bar) |
| **L4-Normal** | General health education, lifestyle advice | Normal display |

### Streaming Output Interception Strategy

1. **Punctuation-based sentence buffering**: Split by Chinese/English punctuation marks; perform detection immediately after each complete sentence is formed.
2. **Push only after detection passes**: Only sentences that pass L1~L4 detection are pushed to the frontend via Wails Events.
3. **L1 blockword instant interruption**: If an L1-level blockword is hit during buffering, **immediately interrupt the Stream**, discard subsequent content, and replace with a standard prompt.
4. **Performance budget**: Sentence buffering + single-sentence detection latency < 20ms.

---

## Emergency Symptom Detection

Independent of the AI reply flow; performs local real-time detection at the user input stage.

| Level | Trigger Conditions | Response Behavior |
|:------|:-------------------|:------------------|
| **Level A — Seek Immediate Care** | Chest pain with difficulty breathing, loss of consciousness, severe bleeding, severe allergy, etc. (~200 rules) | Full-screen red overlay modal (cannot be dismissed); offers "Call 120", "Find Nearby ER", "Continue Consulting" |
| **Level B — Seek Care Soon** | Persistent high fever >3 days, severe abdominal pain, blood in urine, sudden vision loss, etc. (~50 rules) | Red warning banner above input area; user must click "I Understand" before continuing |

**Performance requirement**: Detection latency < 5ms, independent of AI response or network.

---

## Informed Consent and Disclaimer

### First Launch

Non-skippable three-step process:
1. **Core Information Display** — Product nature, service boundaries, data usage, risk notices
2. **Comprehension Check** — Two test questions; must answer correctly to proceed
3. **Active Consent** — Check consent box and click confirm; record encrypted and saved locally

### Every Session

A persistent compliance notice bar at the top of the conversation interface (height <= 40px):
> "This tool provides health information for reference only. It does not diagnose or treat. For emergencies, please call 120."

---

*Last updated: 2026-08-05*
