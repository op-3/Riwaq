<#import "template.ftl" as layout>
<@layout.registrationLayout; section>
<#if section == "header">${msg("loginChooseAuthenticator")}
<#elseif section == "form">
  <form id="kc-select-credential-form" action="${url.loginAction}" method="post" class="choices">
    <#list auth.authenticationSelections as s>
      <button class="choice" type="submit" name="authenticationExecution" value="${s.authExecId}">
        <span class="tile small"><i class="${properties[s.iconCssClass]!"i i-key-round"}" aria-hidden="true"></i></span>
        <span class="text"><strong>${msg(s.displayName)}</strong><span>${msg(s.helpText)}</span></span>
        <i class="i i-chevron-right turn" aria-hidden="true"></i>
      </button>
    </#list>
  </form>
</#if>
</@layout.registrationLayout>
