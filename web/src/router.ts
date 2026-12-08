// SPDX-License-Identifier: MPL-2.0
import { createRouter, createWebHistory } from 'vue-router'
import { setSecondFactorSetupHandler, setUnauthenticatedHandler } from './api/client'
import { useSessionStore } from './stores/session'
import HomeView from './views/HomeView.vue'
import { startPath } from './lib/navTabs'

/** Only same-site paths are accepted as redirect targets after sign-in. */
export function safeNext(next: unknown): string {
  // Control characters and backslashes are refused: browsers drop tabs and
  // newlines while parsing, so "/\t/evil" would become "//evil".
  if (typeof next !== 'string' || !next.startsWith('/') || next.startsWith('//') || /[\u0000-\u001f\u007f\\]/.test(next)) return '/'
  try {
    if (new URL(next, 'https://gomnom.invalid').origin !== 'https://gomnom.invalid') return '/'
  } catch {
    return '/'
  }
  return next.startsWith('/login') ? '/' : next
}

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', name: 'login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/signup', name: 'signup', component: () => import('./views/SignupView.vue'), meta: { public: true } },
    { path: '/verify-email', name: 'verify-email', component: () => import('./views/VerifyEmailView.vue'), meta: { public: true } },
    { path: '/invite', name: 'invite', component: () => import('./views/InviteView.vue'), meta: { public: true } },
    // Shared recipe (ADR 0015); the page asks to sign in itself, so the token in the fragment survives.
    { path: '/share', name: 'share', component: () => import('./views/ShareView.vue'), meta: { public: true } },
    // "/" leads to the member's first tab (see beforeEach).
    { path: '/', name: 'start', component: HomeView },
    { path: '/overview', name: 'home', component: HomeView },
    { path: '/vote', name: 'vote', component: () => import('./views/VoteView.vue') },
    { path: '/vote/:week', name: 'vote-week', component: () => import('./views/VoteView.vue') },
    { path: '/plan', name: 'plan', component: () => import('./views/PlanView.vue') },
    { path: '/plan/:week', name: 'plan-week', component: () => import('./views/PlanView.vue') },
    { path: '/plan/:week/cook/:slot', name: 'cook', component: () => import('./views/CookView.vue') },
    { path: '/shopping', name: 'shopping', component: () => import('./views/ShoppingView.vue') },
    { path: '/shopping/:week', name: 'shopping-week', component: () => import('./views/ShoppingView.vue') },
    { path: '/ratings', name: 'ratings', component: () => import('./views/RatingsView.vue') },
    // Household management (gear next to the household switcher). The
    // pages keep their paths; the layout adds the side menu.
    {
      path: '/manage',
      component: () => import('./views/ManageLayout.vue'),
      children: [
        { path: '', redirect: '/household' },
        { path: '/pantry', name: 'pantry', component: () => import('./views/PantryView.vue') },
        { path: '/recipes', name: 'recipes', component: () => import('./views/RecipesView.vue') },
        { path: '/recipes/new', name: 'recipe-new', component: () => import('./views/RecipeEditView.vue') },
        { path: '/recipes/:id', name: 'recipe', component: () => import('./views/RecipeView.vue') },
        { path: '/recipes/:id/edit', name: 'recipe-edit', component: () => import('./views/RecipeEditView.vue') },
        { path: '/ingredients', name: 'catalog', component: () => import('./views/CatalogView.vue') },
        { path: '/household', name: 'household', component: () => import('./views/HouseholdView.vue') },
        { path: '/household/members', name: 'members', component: () => import('./views/MembersView.vue') },
        { path: '/household/nutrition', name: 'nutrition-target', component: () => import('./views/HouseholdSectionView.vue'), props: { section: 'nutrition' } },
        { path: '/household/recommendations', name: 'recommendations', component: () => import('./views/HouseholdSectionView.vue'), props: { section: 'recommendations' } },
        { path: '/household/notifications', name: 'household-notifications', component: () => import('./views/HouseholdSectionView.vue'), props: { section: 'notifications' } },
        { path: '/household/activity', name: 'audit', component: () => import('./views/AuditView.vue') },
        { path: '/household/ai', name: 'ai', component: () => import('./views/AIView.vue') },
        { path: '/household/integrations', name: 'integrations', component: () => import('./views/IntegrationsView.vue') },
        { path: '/household/integrations/new', name: 'integration-new', component: () => import('./views/IntegrationNewView.vue') },
      ],
    },
    { path: '/account', name: 'account', component: () => import('./views/AccountView.vue') },
    { path: '/allergies', name: 'allergies', component: () => import('./views/AllergiesView.vue') },
    // Consent page of the remote MCP endpoint (ADR 0013); /oauth/authorize sends people here.
    { path: '/connect', name: 'connect', component: () => import('./views/ConnectView.vue') },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./views/NotFoundView.vue'), meta: { public: true } },
  ],
})

router.beforeEach(async (to) => {
  const session = useSessionStore()
  const signedIn = await session.ensure()
  if (to.meta.public) {
    return to.name === 'login' && signedIn ? safeNext(to.query.next) : true
  }
  if (!signedIn) return { name: 'login', query: to.fullPath === '/' ? {} : { next: to.fullPath } }
  // The instance requires a second factor (ADR 0016): only the account
  // page works until it is set up.
  if (session.me?.secondFactorSetupRequired && to.name !== 'account') return { name: 'account', query: { setup2fa: '1' } }
  if (to.path === '/') return startPath(session.user?.navTabs)
  return true
})

setSecondFactorSetupHandler(() => {
  const session = useSessionStore()
  void session.refresh().then(() => {
    if (router.currentRoute.value.name !== 'account') void router.push({ name: 'account', query: { setup2fa: '1' } })
  })
})

setUnauthenticatedHandler(() => {
  useSessionStore().reset()
  const here = router.currentRoute.value
  if (!here.meta.public) void router.push({ name: 'login', query: { next: here.fullPath } })
})
