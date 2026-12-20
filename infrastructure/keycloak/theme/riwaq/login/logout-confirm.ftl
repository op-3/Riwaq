<#import "template.ftl" as layout>
<@layout.registrationLayout; section>
<#if section == "header">${msg("logoutConfirmTitle")}
<#elseif section == "form">
  <form action="${url.logoutConfirmAction}" method="post" data-once>
    <input type="hidden" name="session_code" value="${logoutConfirm.code}">
    <div class="buttons">
      <button class="button primary" name="confirmLogout" id="kc-logout" type="submit" value="true">${msg("doLogout")}</button>
      <#if !logoutConfirm.skipLink && (client.baseUrl)?has_content && (client.clientId!"") != "account"><a class="button quiet" href="${client.baseUrl}">${msg("staySignedIn")}</a></#if>
    </div>
  </form>
</#if>
</@layout.registrationLayout>
