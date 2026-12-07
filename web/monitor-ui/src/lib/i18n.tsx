import i18next, { type InitOptions, type TFunction } from "i18next";
import resourcesToBackend from "i18next-resources-to-backend";
import { createContext, type ReactNode, useContext, useEffect, useMemo } from "react";
import { initReactI18next, useTranslation } from "react-i18next";
import {
  baseOptions,
  currentLanguage,
  DEFAULT_LANGUAGE,
  FALLBACK_LANGUAGE,
  LANGUAGE_KEY,
  languageOptions,
  loadMessages,
  normalizeLanguage,
  supportedLanguages,
} from "./i18nOptions";

export { currentLanguage, LANGUAGE_KEY, languageOptions, normalizeLanguage, supportedLanguages };

/** The values a message may interpolate; i18next reads them as a flat object. */
export type TranslationValues = Record<string, unknown>;

/** One key in one language. The signature every call site already uses. */
export type Translate = (key: string, values?: TranslationValues) => string;

/**
 * The context value.
 *
 * `setLanguage` returns `void | Promise<void>` rather than `Promise<void>`
 * because the stand-in returned without a provider resolves nothing; a caller
 * that wants to wait can still `await` it.
 */
export type I18nContextValue = {
  language: string;
  setLanguage: (nextLanguage: string) => void | Promise<void>;
  t: Translate;
};

let bootstrap: Promise<TFunction> | undefined;

/**
 * Resolves once the active language is usable. Callers must await it before
 * rendering, because until then `t()` returns keys.
 */
export function bootstrapI18n(): Promise<TFunction> {
  if (!bootstrap) {
    bootstrap = (async () => {
      i18next.use(resourcesToBackend(loadMessages)).use(initReactI18next);
      const language = currentLanguage();
      // Probe the active locale before handing over. i18next resolves `init`
      // even when a namespace fails to load, so without this a missing chunk
      // would render raw keys instead of falling back. The probe and the
      // backend resolve the same module record, so this is not a second fetch.
      const usable = await loadMessages(language).then(
        () => true,
        () => false,
      );
      // No `resources` here on purpose: passing them makes i18next treat every
      // language as already bundled and never consult the backend, which is
      // exactly what switching language at runtime needs it to do.
      // `baseOptions()` is written as a plain object literal in a JS-shaped
      // module, so its literals widened (`fallbackLng: boolean` rather than
      // `false`, `load: string` rather than the union). i18next declares the
      // narrow types; the runtime options object is still exactly what
      // `baseOptions()` returns, and this assertion is that one boundary.
      const options = { ...baseOptions(), lng: usable ? language : FALLBACK_LANGUAGE } as unknown as InitOptions;
      return i18next.init(options);
    })();
  }
  return bootstrap;
}

/**
 * Translate outside React, for the helpers that take `t` as an argument.
 * Returns the key itself when i18next has not been initialised yet, which is
 * what i18next would do anyway.
 */
export function translate(language: string, key: string, values: TranslationValues = {}): string {
  if (!i18next.isInitialized) {
    return key;
  }
  return i18next.getFixedT(normalizeLanguage(language))(key, values);
}

const I18nContext = createContext<I18nContextValue | null>(null);

export function I18nProvider({ children }: { children: ReactNode }) {
  const { i18n, t } = useTranslation();
  const language = normalizeLanguage(i18n.resolvedLanguage || i18n.language);

  useEffect(() => {
    document.documentElement.lang = language === "en" ? "en" : "zh-CN";
  }, [language]);

  const value = useMemo<I18nContextValue>(() => {
    const setLanguage = async (nextLanguage: string) => {
      const normalized = normalizeLanguage(nextLanguage);
      window.localStorage.setItem(LANGUAGE_KEY, normalized);
      // Load first, switch second: `changeLanguage` on its own renders one frame
      // with the untranslated keys while the module is still in flight.
      await i18next.loadLanguages(normalized);
      await i18n.changeLanguage(normalized);
    };
    return {
      language,
      setLanguage,
      t: (key, values) => t(key, values),
    };
  }, [i18n, language, t]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

/**
 * The active language, a setter for it, and `t`.
 *
 * Returns the context value, or a stand-in that translates with the default
 * language when there is no provider. `I18nContextValue` writes the shape down
 * once, so a caller does not have to read the union of the two.
 */
export function useI18n(): I18nContextValue {
  const value = useContext(I18nContext);
  if (!value) {
    return {
      language: DEFAULT_LANGUAGE,
      setLanguage: () => {},
      t: (key, values) => translate(DEFAULT_LANGUAGE, key, values),
    };
  }
  return value;
}
