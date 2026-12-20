<#import "template.ftl" as layout>
<@layout.registrationLayout; section>
<#if section == "header">${msg("pageExpiredTitle")}
<#elseif section == "form">
  <div class="buttons">
    <a id="loginRestartLink" class="button primary" href="${url.loginRestartFlowUrl}">${msg("startAgain")}</a>
    <a id="loginContinueLink" class="button quiet" href="${url.loginAction}">${msg("continueWhereLeft")}</a>
  </div>
</#if>
</@layout.registrationLayout>
