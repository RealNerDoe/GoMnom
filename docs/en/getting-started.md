# Getting started

A short tour for new users: sign in, set up the household, invite people, vote, cook, shop. For installation, see the [quick start](quickstart.md) (try it locally) or [operations](operations.md) (real server).

A week in GoMnom:

1. GoMnom proposes dishes for the next week (from your recipes, optionally with AI).
2. Everyone in the household votes until the deadline.
3. The result becomes the meal plan, with cooking days and leftovers.
4. The shopping list follows from it, minus your pantry.
5. After eating, you rate the dishes; that shapes future proposals.

Deadlines run automatically; notifications arrive by push or e-mail.

## 1. Sign in

![Sign-in page](../images/getting-started/en/01-login.png)

- The operator creates the first account on the server (`gomnom user create-owner`). Everyone else joins by invitation link.
- Switch the language at the top right (DE/EN).
- After the first sign-in, add a **passkey** (fingerprint, face or device PIN) under *Account* in the menu behind your avatar. Create recovery codes there as well. If you sign in with a password, you can add an **authenticator app** there too; the password sign-in then also asks for a 6-digit code. Some instances require that for owners and admins.

## 2. Overview

![Overview](../images/getting-started/en/02-overview.png)

At the top are the five areas: **Overview**, **Vote**, **Meal plan**, **Shopping** and **Ratings**. Next to them:

- the **household switcher** (here "Home"), if you belong to several households,
- the **gear** for household management (recipes, ingredients, pantry, settings, members),
- your **avatar** with account, allergies and sign-out.

## 3. Set up the household

![General settings](../images/getting-started/en/03-household.png)

Under gear → *General*, owners and admins set the basics:

- **name**, **time zone** and **default servings**,
- **dietary rules** for everyone (vegetarian, vegan, …): dishes that break them are never proposed,
- the **kitchen appliances** you have,
- the **weekly schedule**: when proposals come, when the vote opens and ends, and when the plan is set. Each step is a number of days before the Monday of the planned week plus a time: 1 to 7 is the week before (1 = Sunday), 8 to 14 the week before last. Next to each step the page shows the resulting weekday.

More areas in the menu on the left: *Recipes* (add your own or import by link), *Ingredients*, *Pantry*, *Nutrition target*, *Recommendations*, *Notifications*, *AI* and *Integrations*.

## 4. Invite people

![Members](../images/getting-started/en/04-members.png)

Under gear → *Members* → *Invite someone*:

1. Pick the **role** (*Member* suits most people; what each role may do is in [roles](roles.md)).
2. Pick how long the link is **valid**.
3. Optionally add a note and an e-mail address; GoMnom then sends the link itself.
4. **Create link** and share it by messenger or e-mail. The link works exactly once.

## 5. Vote

![Vote](../images/getting-started/en/05-vote.png)

While the vote is open, everyone rates each proposed dish:

- **love**, **like**, **neutral**, **rather not** or **veto**.
- A veto rules a dish out. Each dish shows why it was proposed.
- Nobody sees how others vote, only who is done.
- **I'm done** signs you off. You can still change your votes until the deadline. When everyone is done, the vote closes early.

People who have not voted get a reminder. On ties, or with no votes at all, GoMnom decides by fixed rules; if there are too few suitable dishes, owners and admins get a notice.

## 6. Meal plan

![Meal plan](../images/getting-started/en/06-plan.png)

After the vote, the plan is set:

- **Cook** marks the days you cook. **Leftovers from …** uses the dish of an earlier day.
- **I'm away** signs you off for a day. Servings and the shopping list adjust.
- Clicking a dish opens the recipe, with a servings calculator and a step-by-step **cooking mode**.
- Notices at the top (e.g. "leftovers for one day only") come from the food rules.

## 7. Shopping

![Shopping list](../images/getting-started/en/07-shopping.png)

- The list sums up all ingredients of the week, sorted by aisle, in package sizes.
- **Check the pantry**: go through the ingredients and enter what you already have. The list updates right away.
- Add your own items at the top (e.g. washing-up liquid).
- Ticking items off is shared live: when two people shop at the same time, both see the same state.

## 8. Allergies and intolerances

![Allergies and intolerances](../images/getting-started/en/08-allergies.png)

In the menu behind your avatar → *Allergies and intolerances*:

- **Allergens**: the 14 allergens that must be labelled in the EU.
- **Other intolerances**: single ingredients, e.g. cherry, peach, apricot and plum for a stone fruit allergy.
- Both are hard rules: dishes containing them are never proposed, in any of your households.
- This is private. Only you see and change it; others never see whose rule removed a dish.

Preferences (what you like or dislike) only nudge the proposals.

## 9. Rate

After cooking, GoMnom asks for a rating in the evening. **Ratings** lists all open ones. Your stars stay private; the household only sees the average, and only once three people have rated a dish, so nobody's rating can be worked out. Well-rated dishes come back more often, poorly rated ones less often.

## What next?

- Roles and permissions: [roles](roles.md)
- What is stored, export and deletion: [privacy](privacy.md)
- Connect ChatGPT, Claude or Claude Code to propose recipes from a chat: [connect AI apps](ai-apps.md)
- Everything in detail: [documentation](README.md)
