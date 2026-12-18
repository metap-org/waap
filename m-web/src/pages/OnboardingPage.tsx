/**
 * Module 1 — "Add a zone" (UC-20 to UC-28): the flow `docs/06-onboarding-rules-lists.md` and
 * `docs/11-onboarding-dns-resolution.md` describe, and the screen that most clearly is not generic
 * CRUD: creating the record is one of several steps, and the others each call something bespoke
 * (resolve the hostname, probe the origin, prove domain ownership by DNS or by a file, apply a
 * starting set of protections, activate).
 *
 * Where a person has got to is read from the zone itself (verification, protection, origin check),
 * not kept in this component, so the flow can be left and resumed: `/onboarding?zone=<id>` opens at
 * the first step that is not done. Verification and protection are independent, as the spec says:
 * only activating needs both.
 */
import { Fragment, useEffect, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  PageHeader,
  Stepper,
  StepperConnector,
  StepperGroup,
  StepperItem,
} from "@metap/ui";
import { ApiErrorMessage, useAsyncAction } from "@metap/platform-ui";
import {
  ENTITIES,
  transitionRecord,
  useInvalidateWaf,
  useRecord,
  type Domain,
  type Zone,
} from "../api/waf";
import type { Step } from "./onboarding/shared";
import { DetailsStep } from "./onboarding/DetailsStep";
import { ConnectStep } from "./onboarding/ConnectStep";
import { ProtectionStep } from "./onboarding/ProtectionStep";
import { ActivateStep } from "./onboarding/ActivateStep";

/** The first step a zone has not finished: what resuming opens at. */
function stepFor(zone: Zone): Step {
  if (zone.data.verificationStatus !== "verified") return 1;
  if (!zone.data.hasConfig) return 2;
  return 3;
}

export function OnboardingPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();

  const [zoneId, setZoneId] = useState<string | undefined>(
    params.get("zone") ?? undefined,
  );
  const [step, setStep] = useState<Step>(zoneId ? 1 : 0);
  const [error, setError] = useState<string | null>(null);

  // The zone is always read fresh: a preset or a verification changes it on the server.
  const zoneQuery = useRecord<Zone["data"]>(ENTITIES.zones, zoneId);
  const zone = zoneQuery.data as Zone | undefined;
  const domainQuery = useRecord<Domain["data"]>(
    ENTITIES.domains,
    zone?.data.domainId,
  );
  const domain = domainQuery.data as Domain | undefined;

  // Resuming: once the zone has loaded, open at the first unfinished step (once).
  const [resumed, setResumed] = useState(false);
  useEffect(() => {
    if (zone && params.get("zone") && !resumed) {
      setStep(stepFor(zone));
      setResumed(true);
    }
  }, [zone, params, resumed]);

  async function guard(action: () => Promise<void>) {
    await run(async () => {
      setError(null);
      try {
        await action();
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    });
  }

  const verified = zone?.data.verificationStatus === "verified";
  const labels = [
    "stepDetails",
    "stepVerify",
    "stepProtection",
    "stepActivate",
  ] as const;

  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader
        title={t("waf.onboarding.title")}
        description={t("waf.onboarding.description")}
      />

      <Stepper className="mb-6">
        {labels.map((labelKey, index) => (
          <Fragment key={labelKey}>
            {index > 0 ? <StepperConnector /> : null}
            <StepperGroup>
              <StepperItem
                variant={
                  index < step
                    ? "terminal"
                    : index === step
                      ? "current"
                      : "default"
                }
              >
                {t(`waf.onboarding.${labelKey}`)}
              </StepperItem>
            </StepperGroup>
          </Fragment>
        ))}
      </Stepper>

      {error ? (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      ) : null}
      {zoneId && zoneQuery.error ? (
        <ApiErrorMessage error={zoneQuery.error} />
      ) : null}

      {step === 0 ? (
        <DetailsStep
          busy={busy}
          guard={guard}
          onCreated={(id) => {
            setZoneId(id);
            setStep(1);
            invalidate();
          }}
        />
      ) : null}

      {step === 1 && zone ? (
        <ConnectStep
          zone={zone}
          domain={domain}
          domainError={domainQuery.error}
          busy={busy}
          guard={guard}
          onChanged={invalidate}
          onContinue={() => setStep(2)}
        />
      ) : null}

      {step === 2 && zone ? (
        <ProtectionStep
          zone={zone}
          busy={busy}
          guard={guard}
          onApplied={() => {
            invalidate();
            setStep(3);
          }}
          onSkip={() => setStep(3)}
          onManual={() => navigate(`/zones/${zone.id}`)}
        />
      ) : null}

      {step === 3 && zone ? (
        <ActivateStep
          zone={zone}
          verified={verified}
          busy={busy}
          onBack={setStep}
          onActivate={() =>
            guard(async () => {
              await transitionRecord<Zone["data"]>(
                ENTITIES.zones,
                zone.id,
                "activate",
                zone.version,
              );
              invalidate();
              navigate(`/zones/${zone.id}`);
            })
          }
        />
      ) : null}
    </div>
  );
}
