<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<#macro rule name value text><#if value gt 0><li data-rule="${name}" data-value="${value?c}"><i class="i i-circle-x" aria-hidden="true"></i><span>${text}</span></li></#if></#macro>
<@layout.registrationLayout displayMessage=false; section>
<#if section == "header">${msg("updatePasswordTitle")}
<#elseif section == "form">
  <form id="kc-passwd-update-form" action="${url.loginAction}" method="post" data-once>
    <@parts.field name="password-new" label=msg("passwordNew") type="password" autocomplete="new-password" errors=["password", "password-confirm"] autofocus=true />
    <#if messagesPerField.existsError("password")><span class="field-error" aria-live="polite">${kcSanitize(messagesPerField.get("password"))?no_esc}</span>
    <#-- Keycloak reports a refused password (used recently, too common) for the page, not for the field. -->
    <#elseif message?has_content && message.type == "error" && !messagesPerField.existsError("password-confirm")><span class="field-error" aria-live="polite">${kcSanitize(message.summary)?no_esc}</span></#if>
    <ul class="rules" data-rules-for="password-new">
      <@rule name="length" value=(passwordPolicies.length)!0 text=msg("rule.length", ((passwordPolicies.length)!0)?c) />
      <@rule name="upperCase" value=(passwordPolicies.upperCase)!0 text=msg("rule.upperCase", ((passwordPolicies.upperCase)!0)?c) />
      <@rule name="lowerCase" value=(passwordPolicies.lowerCase)!0 text=msg("rule.lowerCase", ((passwordPolicies.lowerCase)!0)?c) />
      <@rule name="digits" value=(passwordPolicies.digits)!0 text=msg("rule.digits", ((passwordPolicies.digits)!0)?c) />
      <@rule name="specialChars" value=(passwordPolicies.specialChars)!0 text=msg("rule.specialChars", ((passwordPolicies.specialChars)!0)?c) />
    </ul>
    <@parts.field name="password-confirm" label=msg("passwordConfirm") type="password" autocomplete="new-password" />
    <label class="check"><input type="checkbox" id="logout-sessions" name="logout-sessions" value="on" checked> <span>${msg("logoutOtherSessions")}</span></label>
    <@parts.submit label=msg("savePassword") />
  </form>
  <script type="module" src="${url.resourcesPath}/js/passwordVisibility.js"></script>
</#if>
</@layout.registrationLayout>
