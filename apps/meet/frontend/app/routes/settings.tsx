import { useState } from "react";
import { useLoaderData } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Card, SettingRow, Switch, useToast } from "@riwaq/ui";
import { failure } from "../components/problem";
import { api, type Preferences } from "../lib/api";

export async function clientLoader() {
  return { prefs: await api.get<Preferences>("/preferences") };
}

// Only what Meet does today is offered here; the rest of the stored preferences wait for their features.
const SHOWN = ["cameraOff", "micOff", "mirror", "noiseFilter"] as const;

export default function Settings() {
  const { prefs: initial } = useLoaderData<typeof clientLoader>();
  const { t } = useI18n();
  const toast = useToast();
  const [prefs, setPrefs] = useState(initial);
  const [saving, setSaving] = useState("");

  // Each switch saves at once; a failure puts it back.
  const set = async (key: (typeof SHOWN)[number], v: boolean) => {
    const before = prefs;
    const next = { ...prefs, [key]: v };
    setPrefs(next);
    setSaving(key);
    try {
      setPrefs(await api.put<Preferences>("/preferences", next));
      toast({ tone: "ok", text: t("settings.saved") });
    } catch (err) {
      setPrefs(before);
      toast({ tone: "bad", text: failure(t, err) });
    } finally {
      setSaving("");
    }
  };

  return (
    <div className="mx-auto flex max-w-[760px] flex-col gap-16">
      <h1 className="text-page">{t("settings.title")}</h1>
      <Card title={t("settings.defaults")}>
        {SHOWN.map((k) => (
          <SettingRow key={k} title={t(`settings.${k}`)} hint={t(`settings.${k}Hint`)}>
            <Switch checked={prefs[k]} disabled={saving === k} label={t(`settings.${k}`)} onChange={(v) => void set(k, v)} />
          </SettingRow>
        ))}
      </Card>
      <p className="text-small text-muted">{t("settings.devicesHint")}</p>
    </div>
  );
}
