<script lang="ts">
  // The first-run wizard (ux onboarding mockup; FR-60, FR-70): account,
  // location, Zigbee stick, done. It starts at the first step that isn't
  // done yet, so closing the page half-way loses nothing.
  import { onDestroy } from 'svelte';
  import {
    codeOf,
    completeOnboarding,
    createFirstAdmin,
    getZigbee,
    type NewUser,
  } from '../api/client';
  import { errorText, t } from '../i18n';
  import { href } from '../router';
  import type { Session } from '../session.svelte';
  import AccountForm from '../settings/AccountForm.svelte';
  import PlaceForm from '../settings/PlaceForm.svelte';

  let { session }: { session: Session } = $props();

  type Step = 'welcome' | 'account' | 'place' | 'stick' | 'done';
  const STEPS: readonly Step[] = ['welcome', 'account', 'place', 'stick', 'done'];
  const POLL_MS = 2000;

  function first(): Step {
    if (!session.progress?.admin_created) return 'welcome';
    return session.progress.location_set ? 'stick' : 'place';
  }
  let step = $state<Step>(first());
  let problem = $state('');
  let busy = $state(false);

  let stick = $state<'looking' | 'missing' | 'ready'>('looking');
  async function look() {
    if (step !== 'stick') return;
    try {
      const z = await getZigbee();
      if (z.adapter_status === 'ready') stick = 'ready';
      else stick = z.reason === 'coordinator_not_found' ? 'missing' : 'looking';
    } catch {
      // the next round tries again
    }
  }
  const poll = setInterval(() => void look(), POLL_MS);
  onDestroy(() => {
    clearInterval(poll);
  });
  $effect(() => {
    if (step === 'stick') void look();
  });

  async function finish(hash: string) {
    busy = true;
    problem = '';
    try {
      await completeOnboarding();
    } catch (err) {
      // finished on another device meanwhile: go on
      if (codeOf(err) !== 'onboarding_completed') {
        problem = errorText(codeOf(err));
        busy = false;
        return;
      }
    }
    location.hash = hash;
    await session.load();
  }
</script>

<main class="gate">
  <div
    class="steps"
    role="img"
    aria-label={t('onboarding.step', { n: STEPS.indexOf(step) + 1, total: STEPS.length })}
  >
    {#each STEPS as s, i (s)}<span class:done={i <= STEPS.indexOf(step)}></span>{/each}
  </div>

  {#if step === 'welcome'}
    <div class="gate-head">
      <div class="gate-icon" aria-hidden="true">🏠</div>
      <h1>{t('onboarding.welcome')}</h1>
      <p class="st-muted">{t('onboarding.welcome_body')}</p>
    </div>
    <button type="button" class="st-btn primary block" onclick={() => (step = 'account')}>
      {t('onboarding.start')}
    </button>
  {:else if step === 'account'}
    <h1>{t('onboarding.account')}</h1>
    <p class="st-muted">{t('onboarding.account_body')}</p>
    <AccountForm
      submit={t('onboarding.continue')}
      save={async (u: NewUser) => {
        await createFirstAdmin(u);
        step = session.progress?.location_set ? 'stick' : 'place';
      }}
    />
  {:else if step === 'place'}
    <h1>{t('onboarding.place')}</h1>
    <p class="st-muted">{t('place.intro')}</p>
    <PlaceForm submit={t('onboarding.continue')} detect saved={() => (step = 'stick')} />
  {:else if step === 'stick'}
    <h1>{t('onboarding.stick')}</h1>
    <p class="note" class:ok={stick === 'ready'} role="status">{t(`onboarding.stick_${stick}`)}</p>
    <p class="st-muted">
      {t(stick === 'ready' ? 'onboarding.stick_tip' : 'onboarding.stick_kinds')}
    </p>
    <button
      type="button"
      class="st-btn block"
      class:primary={stick === 'ready'}
      onclick={() => (step = 'done')}
    >
      {t(stick === 'ready' ? 'onboarding.continue' : 'onboarding.skip')}
    </button>
  {:else}
    <div class="gate-head">
      <div class="gate-icon" aria-hidden="true">🎉</div>
      <h1>{t('onboarding.done')}</h1>
      <p class="st-muted">{t('onboarding.done_body')}</p>
    </div>
    {#if problem}<p class="gate-error" role="alert">{problem}</p>{/if}
    <button
      type="button"
      class="st-btn primary block"
      disabled={busy}
      onclick={() => void finish(href({ name: 'add' }))}
    >
      {t('home.add_first')}
    </button>
    <button
      type="button"
      class="st-btn block"
      disabled={busy}
      onclick={() => void finish(href({ name: 'home' }))}
    >
      {t('onboarding.later')}
    </button>
  {/if}
</main>

<style>
  .steps {
    display: flex;
    gap: 0.4rem;
    margin-bottom: 1.5rem;
  }
  .steps span {
    flex: 1;
    height: 4px;
    border-radius: 2px;
    background: var(--banner);
  }
  .steps span.done {
    background: var(--focus);
  }
  .note {
    padding: 0.8rem;
    border-radius: 10px;
    background: var(--banner);
  }
  .note.ok::before {
    content: '✓ ';
  }
</style>
