<script lang="ts">
  // Location and timezone (FR-72): for sunrise, sunset and time triggers.
  // Saving without a location is fine; only sun triggers need one.
  import { onMount } from 'svelte';
  import { codeOf, getSettings, updateSettings } from '../api/client';
  import { errorText, t } from '../i18n';

  let {
    submit,
    detect = false,
    saved,
  }: { submit: string; detect?: boolean; saved: () => void } = $props();

  const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
  let lat = $state<number | null>(null);
  let lon = $state<number | null>(null);
  let timezone = $state(here);
  let ready = $state(false);
  let busy = $state(false);
  let problem = $state('');
  let locating = $state(false);
  let etag = '';

  // Includes the saved zone and the browser's, which the list may not have
  // under the same name.
  const zones = $derived(
    [...new Set([...Intl.supportedValuesOf('timeZone'), 'UTC', here, timezone])].sort(),
  );
  // Browsers give the position only to pages they consider secure.
  const canLocate = window.isSecureContext && 'geolocation' in navigator;

  onMount(() => {
    void load();
  });
  async function load() {
    try {
      const s = await getSettings();
      etag = s.etag;
      const { latitude, longitude } = s.value.location;
      if (latitude !== 0 || longitude !== 0) [lat, lon] = [latitude, longitude];
      if (!detect) timezone = s.value.timezone;
      ready = true;
    } catch (err) {
      problem = errorText(codeOf(err));
    }
  }

  function locate() {
    locating = true;
    problem = '';
    navigator.geolocation.getCurrentPosition(
      (p) => {
        // Two decimals are about 1 km: enough for the sun, and no more is kept.
        lat = Math.round(p.coords.latitude * 100) / 100;
        lon = Math.round(p.coords.longitude * 100) / 100;
        locating = false;
      },
      () => {
        problem = t('place.no_position');
        locating = false;
      },
    );
  }

  async function save(ev: SubmitEvent) {
    ev.preventDefault();
    if ((lat === null) !== (lon === null)) {
      problem = t('place.both');
      return;
    }
    busy = true;
    problem = '';
    try {
      const place = lat === null ? {} : { location: { latitude: lat, longitude: lon } };
      etag = (await updateSettings({ timezone, ...place }, etag)).etag;
      saved();
    } catch (err) {
      problem = errorText(codeOf(err));
      if (codeOf(err) === 'conflict') await load();
    } finally {
      busy = false;
    }
  }
</script>

<form onsubmit={save}>
  {#if canLocate}
    <button type="button" class="st-btn block" disabled={locating} onclick={locate}>
      {t(locating ? 'place.locating' : 'place.locate')}
    </button>
  {/if}
  <label class="gate-field">
    <span>{t('place.latitude')}</span>
    <input class="st-input" type="number" min="-90" max="90" step="any" bind:value={lat} />
  </label>
  <label class="gate-field">
    <span>{t('place.longitude')}</span>
    <input class="st-input" type="number" min="-180" max="180" step="any" bind:value={lon} />
  </label>
  <p class="st-muted">{t('place.optional')}</p>
  <label class="gate-field">
    <span>{t('place.timezone')}</span>
    <select class="st-select" bind:value={timezone}>
      {#each zones as z (z)}<option value={z}>{z}</option>{/each}
    </select>
  </label>
  {#if problem}<p class="gate-error" role="alert">{problem}</p>{/if}
  <button type="submit" class="st-btn primary block" disabled={busy || !ready}>{submit}</button>
</form>
