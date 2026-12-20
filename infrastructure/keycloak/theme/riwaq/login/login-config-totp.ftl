<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<@layout.registrationLayout displayMessage=!messagesPerField.existsError("totp", "userLabel"); section>
<#if section == "header">${msg("loginTotpTitle")}
<#elseif section == "form">
  <div class="scan">
    <img src="data:image/png;base64, ${totp.totpSecretQrCode}" alt="${msg("qrCode")}" width="200" height="200">
    <div>
      <p class="label">${msg("cantScan")}</p>
      <code id="kc-totp-secret-key" dir="ltr">${totp.totpSecretEncoded}</code>
      <button class="button quiet" type="button" data-copy="kc-totp-secret-key" data-copied="${msg("copied")}"><i class="i i-copy" aria-hidden="true"></i><span>${msg("copy")}</span></button>
    </div>
  </div>
  <form action="${url.loginAction}" id="kc-totp-settings-form" method="post" data-once>
    <div data-code="${totp.policy.digits}"><@parts.field name="totp" label=msg("typeDigits", totp.policy.digits?c) autocomplete="one-time-code" inputmode="numeric" autofocus=true /></div>
    <input type="hidden" name="totpSecret" value="${totp.totpSecret}">
    <#if mode??><input type="hidden" name="mode" value="${mode}"></#if>
    <#if totp.otpCredentials?size gte 1><@parts.field name="userLabel" label=msg("loginTotpDeviceName") ltr=false /><#else><input type="hidden" name="userLabel" value=""></#if>
    <@parts.submit label=msg("turnOn") id="saveTOTPBtn" />
  </form>
</#if>
</@layout.registrationLayout>
