<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<@layout.registrationLayout; section>
<#if section == "header">${msg("recovery-code-config-header")}
<#elseif section == "form">
  <ol id="kc-recovery-codes-list" class="codes" dir="ltr"><#list recoveryAuthnCodesConfigBean.generatedRecoveryAuthnCodesList as code><li>${code[0..3]}-${code[4..7]}-${code[8..]}</li></#list></ol>
  <div class="pair">
    <button class="button secondary" type="button" data-download="kc-recovery-codes-list" data-filename="riwaq-recovery-codes.txt" data-title="${msg("recovery-codes-download-file-header")}"><i class="i i-download" aria-hidden="true"></i><span>${msg("recovery-codes-download")}</span></button>
    <button class="button secondary" type="button" data-copy="kc-recovery-codes-list" data-copied="${msg("copied")}"><i class="i i-copy" aria-hidden="true"></i><span>${msg("recovery-codes-copy")}</span></button>
  </div>
  <form action="${url.loginAction}" id="kc-recovery-codes-settings-form" method="post" data-once>
    <input type="hidden" name="generatedRecoveryAuthnCodes" value="${recoveryAuthnCodesConfigBean.generatedRecoveryAuthnCodesAsString}">
    <input type="hidden" name="generatedAt" value="${recoveryAuthnCodesConfigBean.generatedAt?c}">
    <input type="hidden" name="userLabel" value="${msg("recovery-codes-label-default")}">
    <label class="check"><input type="checkbox" required> <span>${msg("recovery-codes-confirmation-message")}</span></label>
    <@parts.submit label=msg("recovery-codes-action-complete") id="saveRecoveryAuthnCodesBtn" />
  </form>
</#if>
</@layout.registrationLayout>
