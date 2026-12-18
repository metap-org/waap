import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, SectionCard, SelectableItem, toast } from "@metap/ui";
import { PRESETS, applyPreset, type PresetKey, type Zone } from "../../api/waf";

/* ------------------------------------------------------------------ step 2: protection */

export function ProtectionStep({
  zone,
  busy,
  guard,
  onApplied,
  onSkip,
  onManual,
}: {
  zone: Zone;
  busy: boolean;
  guard: (action: () => Promise<void>) => Promise<void>;
  onApplied: () => void;
  onSkip: () => void;
  onManual: () => void;
}) {
  const { t } = useTranslation();
  const [chosen, setChosen] = useState<PresetKey>("essential");
  const apply = () =>
    guard(async () => {
      const res = await applyPreset(zone.id, chosen);
      toast(
        res.data.added.length > 0
          ? t("waf.onboarding.presetApplied", { count: res.data.added.length })
          : t("waf.onboarding.presetNothingNew"),
        { variant: "default" },
      );
      onApplied();
    });

  return (
    <SectionCard
      title={t("waf.onboarding.protectionTitle")}
      description={t("waf.onboarding.protectionDescription")}
    >
      <div className="grid gap-3 sm:grid-cols-3">
        {PRESETS.map((key) => (
          <SelectableItem
            key={key}
            variant="card"
            selected={chosen === key}
            onClick={() => setChosen(key)}
          >
            <div className="font-medium">
              {t(`waf.onboarding.preset.${key}.name`)}
            </div>
            <div className="mt-1 text-xs text-muted-foreground">
              {t(`waf.onboarding.preset.${key}.summary`)}
            </div>
          </SelectableItem>
        ))}
      </div>
      <p className="mt-3 text-xs text-muted-foreground">
        {t("waf.onboarding.presetExplain")}
      </p>
      <div className="mt-3 flex flex-wrap gap-2">
        <Button onClick={apply} disabled={busy}>
          {t("waf.onboarding.applyPreset")}
        </Button>
        <Button variant="outline" onClick={onManual}>
          {t("waf.onboarding.configureManually")}
        </Button>
        <Button variant="ghost" onClick={onSkip}>
          {t("waf.onboarding.skipProtection")}
        </Button>
      </div>
    </SectionCard>
  );
}
