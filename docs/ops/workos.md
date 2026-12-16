# WorkOS setup

How to set up WorkOS AuthKit for sign-in, for staging (task 0-04) and production (task R-02). `docs/design.md` ("Auth and organization onboarding") explains why sign-in works this way; this file covers the dashboard steps.

WorkOS's dashboard changes over time. Where its docs give exact setting names, this file uses them. Where they don't, it says what to look for, and those steps are marked **(confirm)**. Correct this file when the dashboard differs.

## How the app uses WorkOS

- The app sends the browser to `https://api.workos.com/user_management/authorize` with `provider=authkit`, and WorkOS shows its hosted sign-in page.
- WorkOS sends the browser back to `APP_BASE_URL/auth/callback` with a one-time code. The app exchanges the code for the user with one call to `POST /user_management/authenticate`, using the client ID and API key.
- After that the app keeps its own session in Postgres. WorkOS is not called again until sign-out.
- Sign-out sends the browser to `https://api.workos.com/user_management/sessions/logout`, with `return_to` set to `APP_BASE_URL/`.

The app uses no WorkOS SDK, organizations, roles or token claims except the session ID (`sid`), which sign-out needs.

## What we want switched on

| Setting | Value | Why |
| --- | --- | --- |
| Email + one-time code (Magic Auth) | On | The design's email sign-in: a 6-digit code, no passwords or magic links |
| Email + Password | Off | No passwords (design, "Sign-in") |
| Google OAuth | On | Personal Gmail and Google Workspace accounts |
| Microsoft OAuth | On, personal **and** work or school accounts | Personal Microsoft accounts and school Microsoft 365 accounts |
| Sign-up | Open | Consumers create their own accounts |
| Email verification | Always on in WorkOS; nothing to set | The app refuses any email WorkOS reports as unverified |
| MFA | **Optional**, required for staff only (see "MFA for staff") | Required would force every customer to set up an authenticator app |
| SSO (SAML) | Off | Not at launch |
| Custom domain | Undecided | $99 a month, decision due Dec 18, 2026 |

## Environments

WorkOS has a **Staging** and a **Production** environment, switched at the top of the dashboard. Each has its own client ID, API key, redirects, providers and branding.

| WorkOS environment | Used by | Differences |
| --- | --- | --- |
| Staging | Railway staging and local development | Allows `http://localhost` redirects. Offers WorkOS's default Google and Microsoft credentials for testing. Always uses WorkOS's own domain |
| Production | Railway production only | Redirects must be HTTPS. Google and Microsoft need your own credentials. A custom domain is possible (paid) |

WorkOS's default Microsoft credentials allow **personal Microsoft accounts only**. School and work Microsoft accounts need your own Microsoft app registration, even on staging (see "Microsoft").

## Part 1: Staging (task 0-04)

### 1. Account and API keys

1. Sign up at the WorkOS dashboard and create a team for the company. Invite the people who will manage it, and turn on MFA for your own dashboard login.
2. Switch to the **Staging** environment.
3. Open **API Keys** **(confirm the menu name)**. Copy the **Client ID** (starts `client_`) and create or copy a **secret key** (starts `sk_`).
4. Put them in Railway staging as `WORKOS_CLIENT_ID` and `WORKOS_API_KEY`. The key is a secret: never paste it in a chat, a commit or a log. For local work, put the same staging values in your shell (see `docs/ops/local-dev.md`).

### 2. Redirects

1. Go to **Applications**, open the application, and choose the **Redirects** tab.
2. Add these redirect URIs:
   - `https://<staging domain>/auth/callback`
   - `http://localhost:8080/auth/callback`
3. Make the staging one the **default** redirect URI.
4. Look on the same tab for a **sign-out** or **logout redirect** setting **(confirm)**. If it exists, add `https://<staging domain>/` and `http://localhost:8080/`. WorkOS's docs don't say whether `return_to` must be on a list. If sign-out ends on a WorkOS error page instead of the home page, this is the cause.

Use exact paths with no wildcards. The redirect must match `APP_BASE_URL` plus `/auth/callback` exactly, including `https` and no trailing slash.

### 3. Sign-in methods

Under **Authentication**:

1. Turn **Email + Password** off. It is on by default.
2. Turn **Magic Auth** (email code) on **(confirm the toggle name)**.
3. Make sure sign-up is allowed for new users **(confirm; WorkOS mentions an environment-level sign-up setting but not where it is)**.
4. Under **OAuth providers**, open **Google**, choose **Manage**, enable it, and use WorkOS's default credentials for now.
5. Do the same for **Microsoft**. Default credentials allow personal accounts only. To test a school or work account on staging, do "Microsoft" in Part 2 now, against the staging environment.

### 4. MFA for staff

The app gives a staff session only to a user flagged `is_staff` who signs in with an address on `STAFF_EMAIL_DOMAIN`. WorkOS must ask every such sign-in for an authenticator code. That is the setup here.

1. **Authentication > Features**, the **Multi-factor auth** card: choose **Enable**, then **Optional**, then **Save changes**. Do not choose Required, which applies to every customer.
2. **Organizations > Create organization**, named `Staff`.
3. On that organization, add the company's email domain, such as `example.com`, and verify it. Verification adds a DNS TXT record that WorkOS shows you to the domain's DNS. A consumer domain such as `gmail.com` cannot be added.
4. On the organization's page, set its policy to **require multi-factor authentication** **(confirm the wording)**.
5. If the policy screen offers a **domain policy** for the verified domain, use it. WorkOS applies a domain policy to every user with that email domain, member or not.

**Test this before relying on it.** WorkOS's docs describe MFA only as an **organization** policy, applied "when a member selects the specific organization during sign-in", and the app's sign-in doesn't select one. So a staff sign-in may not be asked for a code at all. Test it in step 6 below. If no code is asked for, stop and tell the developer. Two fixes are possible, and each needs a change to the design doc first:

- Add a staff sign-in route that passes `organization_id=<Staff org ID>`. Staff are added as members of the `Staff` organization, and the app grants a staff session only when the access token's `org_id` is that organization.
- Ask WorkOS support whether a domain policy can require MFA.

### 5. Branding

Under **Branding**, set the logo, favicon, colors, and the links to the terms and privacy pages (task 2-12; leave them blank until then). Branding is per environment; production can copy it later.

### 6. Check it on staging

1. Set the five variables in Railway staging (see `docs/ops/railway.md`, "Environment variables") **before** the 0-04 commit deploys. The app refuses to start without them.
2. After the deploy, open the staging home page and choose **Sign in**. You should see the WorkOS hosted page with Email, Google and Microsoft.
3. Sign in once with your own email address. Then mark that account as staff in the staging database:
   ```sql
   update users set is_staff = true where email = '<company address>';
   ```
   The users admin (task 1-14) replaces this. Sign out and in again: a staff session starts only at sign-in.
4. Work through the 0-04 checklist in `docs/ops/railway.md`.

## Part 2: Production (task R-02)

Do this in the **Production** environment. Repeat Part 1 steps 1 to 5 with these differences:

- Redirect URIs use the production domain, HTTPS only: `https://<production domain>/auth/callback`, and `https://<production domain>/` for sign-out. No localhost.
- Keys go in Railway production only. Never copy production keys to a laptop.
- Google and Microsoft need your own credentials, below. WorkOS's default credentials don't exist in production.

### Google

In the **Google Cloud Console**, in a project owned by the company's Google account, not a personal one:

1. **APIs & Services > OAuth consent screen**. User type: **External**, so any Google account can sign in. Fill in the app name, support email, logo, and links to the privacy policy and terms (task 2-12). Add the company domain and the production domain under authorized domains.
2. **Google Auth Platform > Clients > Create client**. Application type: **Web application**. Give the client a name different from the app's name, as WorkOS recommends.
3. In WorkOS, open **Authentication > OAuth providers > Google > Manage** and copy the **Redirect URI** it shows. In Google, under **Authorized redirect URIs**, choose **Add URI** and paste it. Create the client.
4. Copy Google's **client ID** and **client secret** into WorkOS, under **Your app's credentials**, and save.
5. In Google Cloud, on the **Audience** tab, choose **Publish app**, then confirm **Push to Production**. While the app is still in testing mode, everyone outside the test-user list sees "Access blocked".

WorkOS requests only the basic sign-in scopes (email and profile), which normally need no Google review. Don't add other scopes or turn on **Return Google OAuth tokens**. Either can bring in Google's app review and an "unverified app" warning.

A school's Google Workspace admin can block outside apps for their staff. Those teachers can still sign in with an emailed code.

### Microsoft

In the **Microsoft Entra admin center** (portal.azure.com), in the company's own tenant:

1. **App registrations > New registration**. Name it after the product.
2. **Supported account types:** choose **Accounts in any organizational directory and personal Microsoft accounts**. Not "Personal Microsoft accounts only", which is the default, and not "Accounts in any organizational directory" alone, which shuts out personal accounts. In the manifest this is `"signInAudience": "AzureADandPersonalMicrosoftAccount"`.
3. In WorkOS, open **Authentication > OAuth providers > Microsoft > Manage** and copy its **Redirect URI**. In Entra, under **Authentication**, add a **Web** platform with that URI.
4. **Token configuration > Add optional claim**, token type ID: add `email`, `family_name` and `given_name`.
5. **Certificates & secrets > New client secret**. Copy the **value** at once; Entra shows it only once. The longest expiry is 24 months: put the expiry date in the team calendar with a month's warning. Microsoft sign-in stops working the day the secret expires.
6. From **Overview**, copy the **Application (client) ID**. Paste it and the secret into WorkOS under **Your app's credentials**, and save.
7. **Contact WorkOS support to turn on work and school accounts.** WorkOS's docs say AuthKit allows only personal Microsoft accounts until support enables work and school sign-in. Do step 2 first: switching WorkOS over while the Entra app allows personal accounts only breaks sign-in for personal accounts too.
8. Consider **publisher verification** for the app registration, which needs a Microsoft Partner Network ID. Unverified multi-tenant apps are more likely to be blocked by school tenants.

AuthKit treats a work or school account's email as **unverified**, so those users get a one-time code by email the first time, before they reach the app. That is expected.

Many school districts stop teachers from approving outside apps, and those teachers see "Need admin approval". They can still sign in with an emailed code. Support should know this, and the org invite email (task 1-16) can say it.

### Production check

1. Sign in on production with a Gmail account, a personal Microsoft account and a school or work Microsoft account. Each reaches the home page.
2. A staff sign-in asks for an authenticator code.
3. Sign-out returns to the production home page.

## Keeping it running

| What | When | How |
| --- | --- | --- |
| Microsoft client secret | Before its expiry (24 months at most) | Create a new secret in Entra, paste it into WorkOS, then delete the old one |
| WorkOS API key | If exposed, or when someone with access leaves | Create a new key, update the Railway variable, redeploy, then revoke the old key |
| Staff list | When staff join or leave | Set `is_staff` (task 1-14 adds a screen). A staff member who leaves: clear the flag; their staff pages close on the next request |
| Staff MFA reset | Lost authenticator | WorkOS dashboard, the user, **Reset Multi-Factor Auth** |

## Still to confirm

- Whether the logout `return_to` address must be on a list in the dashboard.
- The names of the Magic Auth and sign-up toggles.
- Whether staff are asked for MFA without the app selecting the `Staff` organization (Part 1, step 4). This one matters most.
- Whether `session.revoked` and `user.deleted` events can be delivered by webhook, for the design's phase 0 auth check. WorkOS recommends its events API over webhooks. Nothing in the task list handles them yet.
