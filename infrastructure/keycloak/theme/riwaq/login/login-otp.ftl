<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<@layout.registrationLayout displayMessage=!messagesPerField.existsError("totp"); section>
<#if section == "header">${msg("enterCode")}
<#elseif section == "form">
  <form id="kc-otp-login-form" action="${url.loginAction}" method="post" data-once>
    <#if otpLogin.userOtpCredentials?size gt 1>
      <fieldset class="devices"><legend class="label">${msg("whichDevice")}</legend>
        <#list otpLogin.userOtpCredentials as c><label class="check"><input type="radio" name="selectedCredentialId" value="${c.id}" <#if c.id == otpLogin.selectedCredentialId>checked</#if>> <bdi>${(c.userLabel?has_content)?then(c.userLabel, msg("device", (c?index + 1)?c))}</bdi></label></#list>
      </fieldset>
    </#if>
    <div class="group" data-code="6">
      <label for="otp" class="sr-only">${msg("loginOtpOneTime")}</label>
      <div><input id="otp" name="otp" type="text" class="input" dir="ltr" inputmode="numeric" autocomplete="one-time-code" autofocus <#if messagesPerField.existsError("totp")>aria-invalid="true" aria-describedby="otp-error"</#if>></div>
      <#if messagesPerField.existsError("totp")><span id="otp-error" class="field-error" aria-live="polite">${kcSanitize(messagesPerField.get("totp"))?no_esc}</span></#if>
    </div>
    <button class="button primary" name="login" id="kc-login" type="submit">${msg("verify")}</button>
  </form>
</#if>
</@layout.registrationLayout>
