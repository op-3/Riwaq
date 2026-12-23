import { useState } from "react";
import { useLoaderData } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Card, Segmented, SettingRow, Switch, useToast } from "@riwaq/ui";
import { failure } from "../components/problem";
import { api, type Preferences } from "../lib/api";

export async function clientLoader() {
  return { prefs: await api.get<Preferences>("/preferences") };
}

const SHOWN = ["cameraOff", "micOff", "mirror", "blur", "noiseFilter"] as const;
const INSIDE = ["hideSelf", "dataSaver"] as const;
type Key = (typeof SHOWN)[number] | (typeof INSIDE)[number];

export default function Settings() {
  const { prefs: initial } = useLoaderData<typeof clientLoader>();
  const { t } = useI18n();
  const toast = useToast();
  const [prefs, setPrefs] = useState(initial);
  const [saving, setSaving] = useState("");

  // Each switch saves at once; a failure puts it back.
  const set = async <K extends Key | "layout">(key: K, v: Preferences[K]) => {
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

  const row = (k: Key) => (
    <SettingRow key={k} title={t(`settings.${k}`)} hint={t(`settings.${k}Hint`)}>
      <Switch checked={prefs[k]} disabled={saving === k} label={t(`settings.${k}`)} onChange={(v) => void set(k, v)} />
    </SettingRow>
  );
  return (
    <div className="mx-auto flex max-w-[760px] flex-col gap-16">
      <h1 className="text-page">{t("settings.title")}</h1>
      <Card title={t("settings.defaults")}>
        {SHOWN.map(row)}
      </Card>
      <Card title={t("settings.inside")}>
        <SettingRow title={t("layout.title")} hint={t(`layout.${prefs.layout}Hint`)}>
          <Segmented label={t("layout.title")} value={prefs.layout} options={(["auto", "grid", "speaker"] as const).map((l) => ({ value: l, label: t(`layout.${l}`) }))} onChange={(v) => void set("layout", v)} />
        </SettingRow>
        {INSIDE.map(row)}
      </Card>
      <p className="text-small text-muted">{t("settings.devicesHint")}</p>
    </div>
  );
}
