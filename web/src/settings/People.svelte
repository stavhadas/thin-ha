<script lang="ts">
  // The people who can log in (FR-61): add, change role, set a password,
  // delete.
  import { onMount } from 'svelte';
  import {
    createUser,
    deleteUser,
    listUsers,
    updateUser,
    type NewUser,
    type Role,
    type User,
  } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import AccountForm from './AccountForm.svelte';
  import PasswordForm from './PasswordForm.svelte';

  let { hub }: { hub: Hub } = $props();

  let users = $state<User[] | null>(null);
  let open = $state<{ id: string; what: 'menu' | 'password' | 'delete' } | null>(null);
  let adding = $state(false);
  let role = $state<Role>('user');
  let message = $state('');

  async function load() {
    users = (await hub.run(() => listUsers())) ?? users;
  }
  onMount(() => void load());

  async function setRole(u: User, to: Role) {
    await hub.run(() => updateUser(u.id, { role: to }));
    await load(); // a refused change shows the old role again
  }

  async function remove(u: User) {
    open = null;
    await hub.run(() => deleteUser(u.id));
    await load();
  }
</script>

<h2>{t('access.people')}</h2>
{#if users === null}
  <p class="st-muted">{t('home.loading')}</p>
{:else}
  <ul class="st-list">
    {#each users as u (u.id)}
      {@const me = u.id === hub.me?.id}
      <li>
        <div class="st-row">
          <span class="st-grow">
            <b>{u.display_name}</b>
            {#if me}<span class="st-muted">{t('access.you')}</span>{/if}
            <br /><span class="st-muted">
              {u.username} · {t(u.role === 'admin' ? 'access.admin' : 'access.user')}
            </span>
          </span>
          {#if !me}
            <button
              type="button"
              class="st-btn"
              aria-expanded={open?.id === u.id}
              aria-label={t('access.edit_named', { name: u.display_name })}
              onclick={() => {
                message = '';
                open = open?.id === u.id ? null : { id: u.id, what: 'menu' };
              }}
            >
              ✎
            </button>
          {/if}
        </div>
        {#if open?.id === u.id}
          {#if open.what === 'menu'}
            <div class="au-form">
              <label class="au-field">
                <span>{t('access.role')}</span>
                <select
                  class="st-select"
                  value={u.role}
                  onchange={(ev) => void setRole(u, ev.currentTarget.value as Role)}
                >
                  <option value="user">{t('access.user')}</option>
                  <option value="admin">{t('access.admin')}</option>
                </select>
              </label>
              <p class="st-muted">{t('access.role_hint')}</p>
              <button
                type="button"
                class="st-btn block"
                onclick={() => (open = { id: u.id, what: 'password' })}
              >
                {t('access.set_password')}
              </button>
              <button
                type="button"
                class="st-btn danger block"
                onclick={() => (open = { id: u.id, what: 'delete' })}
              >
                {t('access.delete')}
              </button>
            </div>
          {:else if open.what === 'password'}
            <PasswordForm
              user={u}
              done={(ok) => {
                open = null;
                if (ok) message = t('access.password_set', { name: u.display_name });
              }}
            />
          {:else}
            <div class="st-confirm" role="alertdialog" aria-labelledby="del-user">
              <p id="del-user">{t('access.delete_confirm', { name: u.display_name })}</p>
              <button type="button" class="st-btn danger block" onclick={() => void remove(u)}>
                {t('access.delete')}
              </button>
              <button type="button" class="st-btn block" onclick={() => (open = null)}>
                {t('common.cancel')}
              </button>
            </div>
          {/if}
        {/if}
      </li>
    {/each}
  </ul>
  {#if message}<p role="status">{message}</p>{/if}

  {#if adding}
    <div class="au-block">
      <h2>{t('access.add')}</h2>
      <AccountForm
        submit={t('access.add')}
        save={async (u: NewUser) => {
          await createUser({ ...u, role });
          message = t('access.added', { name: u.display_name });
          adding = false;
          await load();
        }}
      >
        <label class="gate-field">
          <span>{t('access.role')}</span>
          <select class="st-select" bind:value={role}>
            <option value="user">{t('access.user')}</option>
            <option value="admin">{t('access.admin')}</option>
          </select>
        </label>
        <p class="st-muted">{t('access.role_hint')}</p>
      </AccountForm>
      <button type="button" class="st-btn block" onclick={() => (adding = false)}>
        {t('common.cancel')}
      </button>
    </div>
  {:else}
    <button
      type="button"
      class="st-btn block"
      onclick={() => {
        role = 'user';
        message = '';
        adding = true;
      }}
    >
      {t('access.add_button')}
    </button>
  {/if}
{/if}
