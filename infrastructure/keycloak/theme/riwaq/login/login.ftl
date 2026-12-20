<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<#import "passkeys.ftl" as passkeys>
<#assign wrong = messagesPerField.existsError("username", "password")>
<#-- One provider can be the main way to sign in. Then the page first offers to go there, and the form with the
     password is one step away. After a wrong try, or while linking an account, the form comes first. -->
<#assign main = "">
<#if realm.password && social?? && social.providers?has_content && !wrong && !(login.username?has_content) && !(message?has_content)>
  <#list social.providers as p><#if (p.guiOrder!"")?string == "1"><#assign main = p><#break></#if></#list>
</#if>
<@layout.registrationLayout displayMessage=!wrong; section>
<#if section == "header"><#if main?has_content><span class="when-main">${msg("continueTo", main.displayName!main.alias)}</span><span class="when-form">${msg("loginAccountTitle")}</span><#else>${msg("loginAccountTitle")}</#if>
<#elseif section == "before"><#if main?has_content><p class="pair when-main" aria-hidden="true"><span class="tile"><img src="${url.resourcesPath}/img/riwaq-mark-dark.svg" alt="" width="30" height="30"></span><i class="i i-arrow-right"></i><span class="tile plain"><i class="i i-building-2"></i></span></p></#if>
<#elseif section == "form">
  <#if main?has_content>
    <div class="go-main when-main">
      <p class="hint">${msg("continueToHint")}</p>
      <div class="buttons"><a id="go-main" class="button primary" href="${main.loginUrl}" data-once>${msg("doContinue")}</a><a class="button quiet" href="#another">${msg("signInAnotherWay")}</a></div>
    </div>
    <span id="another"></span>
  </#if>
  <#if realm.password>
    <#if wrong><@parts.alert tone="bad" title=kcSanitize(messagesPerField.getFirstError("username", "password"))?no_esc text=msg("wrongHint") /></#if>
    <form id="kc-form-login" class="when-form" action="${url.loginAction}" method="post" data-once>
      <#if !usernameHidden??>
        <@parts.field name="username" label=msg("email") value=(login.username!"") autocomplete=(enableWebAuthnConditionalUI?has_content)?then("username webauthn", "username") inputmode="email" errors=["username", "password"] invalidOnly=true autofocus=!(login.username?has_content) />
      </#if>
      <@parts.field name="password" label=msg("password") type="password" autocomplete="current-password" errors=["username", "password"] invalidOnly=true autofocus=(login.username?has_content || usernameHidden??) />
      <div class="options">
        <#if realm.rememberMe && !usernameHidden??><label class="check"><input id="rememberMe" name="rememberMe" type="checkbox" <#if login.rememberMe??>checked</#if>> <span>${msg("rememberMe")}</span></label><#else><span></span></#if>
        <#if realm.resetPasswordAllowed><a href="${url.loginResetCredentialsUrl}">${msg("doForgotPassword")}</a></#if>
      </div>
      <input type="hidden" id="id-hidden-input" name="credentialId" value="${(auth.selectedCredential)!""}">
      <button class="button primary" name="login" id="kc-login" type="submit">${msg("doLogIn")}</button>
    </form>
  </#if>
  <@passkeys.conditionalUIData />
  <script type="module" src="${url.resourcesPath}/js/passwordVisibility.js"></script>
<#elseif section == "socialProviders">
  <#if realm.password && social?? && social.providers?has_content>
    <p class="or when-form"><span>${msg("or")}</span></p>
    <div class="buttons when-form"><#list social.providers as p><a id="social-${p.alias}" class="button secondary" href="${p.loginUrl}" data-once><i class="i i-building-2" aria-hidden="true"></i><span>${msg("continueWith", p.displayName!p.alias)}</span></a></#list></div>
  </#if>
</#if>
</@layout.registrationLayout>
